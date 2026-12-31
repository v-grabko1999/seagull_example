// Run with node --test test/pwa-retry.mjs. Keys and builds stay in a temporary tree.
import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtemp, rm } from 'node:fs/promises'
import { createRequire } from 'node:module'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'
import { copyIsolatedChat, isolatedEnv } from './isolated-chat.mjs'

const { chromium } = createRequire(new URL('../../seagull-rpc-ts/package.json', import.meta.url))('playwright-core')
const source = fileURLToPath(new URL('../', import.meta.url))
const button = (page, name) => page.getByRole('button', { name, exact: true })

async function freeAddress() {
  const listener = createServer()
  listener.listen(0, '127.0.0.1')
  await once(listener, 'listening')
  const port = listener.address().port
  await new Promise((resolve) => listener.close(resolve))
  return '127.0.0.1:' + port
}

async function register(browser, url, name, errors, control) {
  const profile = await browser.newContext()
  const page = await profile.newPage()
  page.setDefaultTimeout(20000)
  page.on('pageerror', (e) => errors.push(e.message))
  // Force the tested route to stay on WS. No application code is changed.
  await page.addInitScript(() => { window.RTCPeerConnection = undefined })
  if (control) {
    await page.routeWebSocket('**/rpc', (ws) => {
      control.socket = ws
      const server = ws.connectToServer()
      server.onMessage((frame) => {
        if (control.drop) control.dropped.resolve(true)
        else ws.send(frame)
      })
    })
  }
  await page.goto(url)
  await page.getByRole('link', { name: 'Create account' }).click()
  await page.locator('input[name=login]').fill(name)
  await page.locator('input[name=password]').fill('only-for-this-test')
  await button(page, 'Create account').click()
  await page.getByRole('log').waitFor()
  return page
}

test('PWA repeats a committed operation after losing the response and reconnecting', { timeout: 300000 }, async () => {
  const dir = await mkdtemp(join(tmpdir(), 'seagull-pwa-retry-'))
  let child, browser
  try {
    const root = copyIsolatedChat(source, dir)
    const env = isolatedEnv(root)
    execFileSync('go', ['tool', 'seagull', 'key', 'reset'], { cwd: root, env, timeout: 180000, stdio: 'inherit' })
    execFileSync('make', ['server'], { cwd: root, env, timeout: 240000, stdio: 'inherit' })
    const addr = await freeAddress()
    child = spawn(join(root, 'bin', 'seagull-server'), ['-addr', addr, '-db', join(dir, 'chat.db')],
      { cwd: dir, stdio: ['ignore', 'ignore', 'pipe'] })
    let output = ''
    child.stderr.setEncoding('utf8').on('data', (s) => { output = (output + s).slice(-4096) })
    const until = Date.now() + 15000
    while (!output.includes('Seagull RPC')) {
      if (child.exitCode !== null || Date.now() > until) throw new Error('server not ready: ' + output)
      await delay(25)
    }
    const errors = []
    browser = await chromium.launch({ channel: 'chrome', headless: true })
    const url = 'http://' + addr
    const observer = await register(browser, url, 'Observer', errors)
    const control = { drop: false, dropped: Promise.withResolvers(), socket: undefined }
    const sender = await register(browser, url, 'RetryBrowser', errors, control)
    const text = 'retry after a lost response'
    await sender.getByRole('textbox', { name: 'Message' }).fill(text)
    control.drop = true
    await button(sender, 'Send').click()
    // The other user receives the event only after the transaction commits.
    await observer.getByRole('log').getByText(text, { exact: true }).waitFor()
    // The observer and sender use separate connections. Either can receive a frame first.
    const dropped = await Promise.race([control.dropped.promise, delay(5000, false, { ref: false })])
    assert.ok(dropped, 'no sender frames were withheld')
    await control.socket.close()
    control.drop = false
    await sender.getByRole('log').getByText(text, { exact: true }).waitFor({ timeout: 30000 })
    const draft = sender.getByRole('textbox', { name: 'Message' })
    await draft.fill(text)
    await button(sender, 'Send').click()
    await sender.waitForFunction(() => document.querySelector('input[aria-label="Message"]')?.value === '')
    assert.equal(await sender.getByRole('log').getByText(text, { exact: true }).count(), 1)
    assert.equal(await observer.getByRole('log').getByText(text, { exact: true }).count(), 1)
    // Acknowledgement clears the pending ID, so a new send creates a new row.
    await draft.fill(text)
    await button(sender, 'Send').click()
    await observer.waitForFunction((body) => [...document.querySelectorAll('[role="log"] article')].filter(
      (entry) => entry.textContent.includes(body)).length === 2, text)
    await observer.reload()
    await observer.getByRole('log').getByText(text, { exact: true }).first().waitFor()
    assert.equal(await observer.getByRole('log').getByText(text, { exact: true }).count(), 2)
    await button(sender, 'Sign out').click()
    await sender.locator('input[name=login]').waitFor()
    // A reset-related disconnect must not schedule an unintended restore.
    await delay(3500)
    assert.equal(await sender.locator('input[name=login]').count(), 1)
    await sender.locator('input[name=login]').fill('RetryBrowser')
    await sender.locator('input[name=password]').fill('only-for-this-test')
    await button(sender, 'Sign in').click()
    await sender.getByRole('log').getByText(text, { exact: true }).first().waitFor()
    assert.deepEqual(errors, [])
  } finally {
    await browser?.close()
    if (child && child.exitCode === null && child.signalCode === null) {
      const exited = once(child, 'exit')
      child.kill('SIGTERM')
      const force = setTimeout(() => child.kill('SIGKILL'), 5000)
      try { await exited } finally { clearTimeout(force) }
    }
    await rm(dir, { recursive: true, force: true })
  }
})
