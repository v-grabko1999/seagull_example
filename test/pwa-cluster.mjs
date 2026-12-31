// Run with node --test test/pwa-cluster.mjs. Builds and keys stay in a temporary tree.
// Every process uses the same temporary working directory and SQLite file.
import assert from 'node:assert/strict'
import { execFile, execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtemp, readFile, rm } from 'node:fs/promises'
import { createRequire } from 'node:module'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'
import { promisify } from 'node:util'
import { copyIsolatedChat, isolatedEnv } from './isolated-chat.mjs'

const execFileAsync = promisify(execFile)

const require = createRequire(new URL('../../seagull-rpc-ts/package.json', import.meta.url))
const { chromium } = require('playwright-core')
const source = fileURLToPath(new URL('../', import.meta.url))

async function freeAddress() {
  const listener = createServer()
  listener.listen(0, '127.0.0.1')
  await once(listener, 'listening')
  const port = listener.address().port
  await new Promise((resolve) => listener.close(resolve))
  return '127.0.0.1:' + port
}

async function stop(child, signal = 'SIGTERM') {
  if (child.exitCode !== null || child.signalCode !== null || !child.pid) return
  const exited = once(child, 'exit')
  child.kill(signal)
  const force = setTimeout(() => child.kill('SIGKILL'), 5000)
  try { await exited } finally { clearTimeout(force) }
}

const button = (page, name) => page.getByRole('button', { name, exact: true })
async function register(browser, url, name, errors) {
  const profile = await browser.newContext({ acceptDownloads: true })
  const page = await profile.newPage()
  page.setDefaultTimeout(15000)
  page.on('pageerror', (e) => errors.push(e.message))
  // Count real browser writes on the upgraded path before any peer stream exists.
  await page.addInitScript(() => {
    window.rtcWrites = 0
    const send = RTCDataChannel.prototype.send
    RTCDataChannel.prototype.send = function (data) {
      send.call(this, data)
      window.rtcWrites++
    }
  })
  await page.goto(url)
  await page.getByRole('link', { name: 'Create account' }).click()
  await page.locator('input[name=login]').fill(name)
  await page.locator('input[name=password]').fill('only-for-this-test')
  await button(page, 'Create account').click()
  await page.getByRole('log').waitFor()
  await page.waitForFunction(() => navigator.serviceWorker.controller !== null)
  const entryCached = await page.evaluate(async () => {
    const entry = document.querySelector('script[type="module"][src]')
    return entry && (await caches.match(entry.src))?.ok
  })
  assert.ok(entryCached, 'the service worker must cache the built application entry point')
  return page
}

async function send(page, peer, text) {
  await page.getByRole('textbox', { name: 'Message' }).fill(text)
  await button(page, 'Send').click()
  for (const p of [page, peer]) {
    await p.getByRole('log').getByText(text, { exact: true }).waitFor()
  }
}

test('PWA clients survive profile joins, node crashes and a server restart', { timeout: 480000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'seagull-e2e-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const root = copyIsolatedChat(source, dir)
  const bin = join(root, 'bin')
  const addr = await freeAddress()
  const admin = await freeAddress()
  const url = 'http://' + addr
  const db = join(dir, 'chat.db')
  const credentials = (id) => join(dir, id + '.json')
  const children = []
  const errors = []
  async function start(name, args, ready) {
    const child = spawn(join(bin, 'seagull-' + name), args, { cwd: dir, stdio: ['ignore', 'ignore', 'pipe'] })
    children.push(child)
    let output = ''
    child.stderr.setEncoding('utf8').on('data', (s) => {
      output = (output + s).slice(-4096)
    })
    let failure
    child.on('error', (err) => { failure = err })
    const end = Date.now() + 15000
    while (!output.includes(ready)) {
      if (failure) throw failure
      if (Date.now() > end || child.exitCode !== null || child.signalCode !== null) {
        throw new Error(name + ' did not become ready: ' + output)
      }
      await delay(25)
    }
    return child
  }
  async function waitSessions(profile, count) {
    const until = Date.now() + 20000
    let sessions = []
    while (Date.now() < until) {
      sessions = await (await fetch(`http://${admin}/api/sessions`)).json()
      if (sessions.filter(s => s.Side === 'server' && s.State === 'active' && s.Transport === profile &&
        s.Paths.some(p => p.Transport === 'ws')).length >= count) return
      await delay(25)
    }
    assert.fail(`missing ${count} active server sessions upgraded from ws to ${profile}: ${JSON.stringify(sessions)}`)
  }
  async function waitNode(id, transport) {
    const until = Date.now() + 20000
    let nodes = []
    while (Date.now() < until) {
      nodes = await (await fetch(`http://${admin}/api/nodes`)).json()
      const node = nodes.find(n => n.ID === id)
      if (transport ? node?.Transport === transport : !node) return
      await delay(25)
    }
    assert.fail(`node ${id} did not reach ${transport || 'disconnected'}: ${JSON.stringify(nodes)}`)
  }
  const issue = (profile, id) => execFileAsync(join(bin, 'seagull-server'),
    ['issue-node', '-profile', profile, '-id', id, '-out', credentials(id)], { cwd: dir })
  const worker = (profile, id) => start('node-' + profile,
    ['-server', url, '-config', credentials(id), '-db', db], 'Node ready')
  const server = () => start('server', ['-addr', addr, '-db', db, '-dev', '-dev-port', admin.split(':')[1]], 'Seagull RPC')
  let browser
  try {
    const env = isolatedEnv(root)
    execFileSync('go', ['tool', 'seagull', 'key', 'reset'], {cwd:root, env, timeout:180000, stdio:'inherit'})
    execFileSync('make', ['server'], {cwd:root, env, timeout:300000, stdio:'inherit'})
    let serverProcess = await server()
    for (const [profile, id] of [['chat', 'chat-one'], ['chat', 'chat-two'],
      ['video', 'video-one'], ['chat-video', 'both-one']]) await issue(profile, id)
    await assert.rejects(execFileAsync(join(bin, 'seagull-node-chat'),
      ['-server', url, '-config', credentials('video-one'), '-db', db], { cwd: dir }),
    (error) => error.code !== 0 && /The credential profile does not match the node/.test(error.stderr))
    browser = await chromium.launch({ channel: 'chrome', headless: true })
    const a = await register(browser, url, 'BrowserA', errors)
    const b = await register(browser, url, 'BrowserB', errors)
    const messages = ['local', 'chat one', 'two chat nodes', 'after crash', 'combined', 'after restart', 'local again']
    await waitSessions('webrtc', 2)
    const pages = [a, b]
    const writes = await Promise.all(pages.map(page => page.evaluate(() => window.rtcWrites)))
    await send(a, b, messages[0])
    for (const [i, page] of pages.entries()) {
      await page.waitForFunction(before => window.rtcWrites > before, writes[i])
    }
    const first = await worker('chat', 'chat-one')
    await waitNode('chat-one', 'quic')
    await send(a, b, messages[1])
    const second = await worker('chat', 'chat-two')
    await send(a, b, messages[2])
    await button(a, 'Refresh list').click()
    const target = a.locator('#target')
    const option = target.locator('option').filter({ hasText: 'BrowserB' })
    await option.waitFor({ state: 'attached' })
    await target.selectOption(await option.getAttribute('value'))
    await send(a, b, 'private')
    await target.selectOption('')
    await stop(first, 'SIGKILL')
    // SIGKILL sends no QUIC close. Wait for the gateway to observe the
    // disconnect before sending a new operation with a known route.
    await waitNode('chat-one', '')
    await send(b, a, messages[3])
    await stop(second)
    const combined = await worker('chat-video', 'both-one')
    const video = await worker('video', 'video-one')
    await button(a, 'Video player').click()
    await a.waitForFunction(() => document.querySelector('video')?.currentTime > 0)
    await send(a, b, messages[4])
    await button(a, 'Close video').click()
    await b.reload()
    await b.getByRole('log').getByText(messages[4], { exact: true }).waitFor()
    assert.equal(await b.getByRole('log').getByText('private', {exact:true}).count(), 0)
    const [download] = await Promise.all([b.waitForEvent('download'), button(b, 'Download history').click()])
    const file = await readFile(await download.path(), 'utf8')
    assert.deepEqual(file.trim().split('\n').map((line) => JSON.parse(line).body), messages.slice(0, 5))
    await Promise.all([send(a, b, 'concurrent-a'), send(b, a, 'concurrent-b')])
    // Restart the server with the same DB and authority, then rejoin profiles.
    await stop(combined)
    await stop(video)
    await stop(serverProcess)
    serverProcess = await server()
    const rejoined = await worker('chat-video', 'both-one')
    await a.reload()
    await b.reload()
    await a.getByRole('log').waitFor()
    await b.getByRole('log').getByText('concurrent-a', { exact: true }).waitFor()
    await b.getByRole('log').getByText('concurrent-b', { exact: true }).waitFor()
    await waitNode('both-one', 'quic')
    await waitSessions('webrtc', 2)
    await send(a, b, messages[5])
    await stop(rejoined)
    const rejoinedAgain = await worker('chat', 'chat-one')
    await stop(rejoinedAgain)
    await send(b, a, messages[6])
    await button(b, 'Sign out on all devices').click()
    await button(b, 'Revoke access').click()
    await b.locator('input[name=login]').waitFor()
    await button(a, 'Sign out').click()
    await a.locator('input[name=login]').waitFor()
    assert.deepEqual(errors, [])
  } finally {
    await browser?.close()
    for (const child of children.reverse()) await stop(child)
    await rm(dir, { recursive: true, force: true })
  }
})
