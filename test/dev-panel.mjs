// Runs only from TestDeveloperTraceOutbox against its isolated dev viewer.
import { createRequire } from 'node:module'
import { join } from 'node:path'

const sdk = new URL('../../seagull-rpc-ts/', import.meta.url)
const require = createRequire(new URL('package.json', sdk))
const { chromium } = require('playwright-core')
const [url, direct, linked] = process.argv.slice(2)
const endpoint = new URL(url)
if (endpoint.protocol !== 'http:' || endpoint.hostname !== '127.0.0.1' || !endpoint.port || !/^[0-9a-f]{32}$/.test(direct) || !/^[0-9a-f]{32}$/.test(linked)) {
  throw new Error('Expected the local panel address and two trace IDs')
}
const privateValues = JSON.parse(process.env.SEAGULL_DEV_PRIVATE || '[]').filter(Boolean)
const shots = process.env.SEAGULL_DEV_SHOTS || ''
const browser = await chromium.launch({ channel: 'chrome', headless: true })

function findItem(page, id) {
  return page.locator(`#list button.item[data-id="${id}"]`)
}
async function noLeak(page) {
  const html = await page.locator('html').evaluate(el => el.outerHTML)
  if (privateValues.some(value => html.includes(value))) throw new Error('Private data appeared in the panel DOM')
}
async function noHorizontalOverflow(page) {
  const overflow = await page.evaluate(() => ({ width: document.documentElement.clientWidth, content: document.documentElement.scrollWidth }))
  if (overflow.content > overflow.width + 1) throw new Error(`Horizontal page overflow ${overflow.content} > ${overflow.width}`)
}
async function optionContaining(page, selector, term) {
  const value = await page.locator(selector).locator('option').evaluateAll((options, term) => options.find(option => (option.value + ' ' + option.textContent).toLowerCase().includes(term))?.value, term)
  if (value === undefined) throw new Error(`Missing required parameter ${selector}`)
  await page.locator(selector).selectOption(value)
}
async function exercise(viewport, label) {
  const context = await browser.newContext({ viewport })
  try {
    const page = await context.newPage()
    const errors = []
    page.on('pageerror', error => errors.push(error.message))
    await page.route('**/*', route => {
      const u = new URL(route.request().url())
      return u.protocol === 'http:' && u.host === endpoint.host ? route.continue() : route.abort()
    })
    await page.goto(url, { waitUntil: 'domcontentloaded' })
    async function open(view) {
      await page.locator('#' + view + 'Tab').click()
      await page.locator('#' + view).waitFor({ state: 'visible' })
    }
    async function inspect(name) {
      await noLeak(page)
      await noHorizontalOverflow(page)
      if (shots) await page.screenshot({ path: join(shots, `dev-panel-${label}-${name}.png`) })
    }
    await page.locator('#overview .sample').first().waitFor()
    await inspect('overview')
    await open('nodes')
    await page.locator('#nodes .card').filter({ hasText: 'dev-chat' }).first().waitFor()
    await inspect('nodes')
    await open('keys')
    await page.locator('#keys .fingerprint').first().waitFor()
    await inspect('keys')
    await open('logs')
    await page.locator('#level').selectOption('ERROR')
    const failed = page.locator('#logContent details').filter({ hasText: 'Chat.Send' }).first()
    await failed.locator('summary').click()
    await failed.locator('.inside').waitFor()
    await inspect('logs')
    await failed.getByRole('link', { name: /Open trace/ }).click()
    await page.locator('#detail .tag.error').first().waitFor()
    await page.locator('#detail .identity a[href^="#sessions/"]').first().click()
    const session = page.locator('#sessionContent details').first()
    await session.locator('summary').click()
    await session.getByText('Session events').waitFor()
    await inspect('sessions')
    await session.getByRole('link', { name: /Session requests/ }).click()
    await findItem(page, direct).waitFor()
    await page.locator('#query').fill('Chat.Send')
    await page.locator('#list button.item').first().waitFor({ timeout: 20000 })
    await findItem(page, direct).click()
    await page.locator('#detail .row').first().waitFor({ timeout: 10000 })
    const row = page.locator('#detail .row').first()
    await row.click()
    await page.locator('#detail .step:not(.head)').first().waitFor({ timeout: 10000 })
    await noLeak(page)
    await noHorizontalOverflow(page)
    if (shots) await page.screenshot({ path: join(shots, `dev-panel-${label}-trace.png`) })

    await page.locator('#callbacks').check()
    await findItem(page, direct).waitFor({ state: 'visible' })
    await findItem(page, linked).click()
    const related = page.locator('#detail .related').first()
    await related.waitFor({ state: 'visible' })
    const batch = await related.getAttribute('title')
    if (!/^[0-9a-f]{32}$/.test(batch) || batch === linked) throw new Error('Invalid event batch link')
    await related.click()
    await page.locator('#detail code').filter({ hasText: batch }).waitFor()
    await page.locator(`#detail .related[title="${linked}"]`).click()
    await page.locator('#detail code').filter({ hasText: linked }).waitFor()
    await noLeak(page)
    await page.locator('#live').click()
    await page.getByRole('button', { name: 'Resume' }).waitFor()
    await page.locator('#live').click()
    await page.getByRole('button', { name: 'Pause' }).waitFor()

    await page.locator('#stagesTab').click()
    await page.locator('#metrics tr').first().waitFor({ timeout: 10000 })
    await optionContaining(page, '#side', 'gateway.node')
    await optionContaining(page, '#channel', 'quic')
    await page.waitForFunction(() => {
      const rows = [...document.querySelectorAll('#metrics tr')]
      return rows.length > 0 && rows.every(row => /quic/i.test(row.textContent))
    }, null, { timeout: 10000 })
    await noLeak(page)
    await noHorizontalOverflow(page)
    if (shots) await page.screenshot({ path: join(shots, `dev-panel-${label}-stages.png`) })
    if (errors.length) throw new Error(`Page errors: ${errors.join('; ')}`)
  } finally { await context.close() }
}
try {
  await exercise({ width: 1440, height: 900 }, 'desktop')
  await exercise({ width: 390, height: 844 }, 'mobile')
  console.log('Checked the dev panel on desktop and mobile')
} finally { await browser.close() }
