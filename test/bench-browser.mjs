// Started by TestBrowserChatDelivery on an isolated chat server. Use the real
// generated TypeScript API in Chrome, with no Vue rendering in the timer.
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const sdk = new URL('../../seagull-rpc-ts/', import.meta.url)
const require = createRequire(new URL('package.json', sdk))
const { chromium } = require('playwright-core')
const { build } = await import(pathToFileURL(require.resolve('vite')).href)
const [url, transport, key, ...numbers] = process.argv.slice(2)
const [clients, warmup, messages] = numbers.map(Number)
if (new URL(url).hostname !== '127.0.0.1' || !['ws', 'webrtc'].includes(transport)) {
  throw new Error('Expected a local demo server and ws or webrtc')
}

// This function and all its callbacks run in the same browser page.
async function run({ transport, key, clients, warmup, messages }) {
  const { createClient, RpcClient, SeagullChannel, bindInboxReceive } = await import('/bench-api.js')
  const pending = new Map()
  const connections = []
  const seen = Array(clients).fill(0)
  const check = (ok, message) => { if (!ok) throw new Error(message) }
  const deadline = AbortSignal.timeout(90000)
  let fail
  const failure = new Promise((_, reject) => { fail = reject })
  deadline.addEventListener('abort', () => fail(deadline.reason), { once: true })

  async function login(index) {
    const changes = []
    const channel = new SeagullChannel({
      url: location.origin.replace(/^http/, 'ws') + '/rpc',
      serverKeyID: 'seagull', serverPublicKey: key,
      enableWebRTC: transport === 'webrtc', enableResumption: false,
    })
    const client = new RpcClient({
      channel, credentials: new Uint8Array(), timeoutMs: 10000,
      onSession: ({ state, session }) => {
        // WebRTC also reports the selected ICE candidate on the same carrier.
        const identity = [state, session?.sessionID, session?.channelID, session?.activeTransport].join('/')
        if (identity !== changes.at(-1)?.identity) changes.push({ identity, profile: session?.activeTransport })
      },
    })
    connections.push(client)
    bindInboxReceive(client, async m => {
      try {
        const item = pending.get(m.OperationID)
        check(item && item.author === m.Author && item.body === m.Body, 'unexpected message')
        check(Number(m.ID) === ++seen[index], 'gap, reordering or duplicated ID')
        check(!item.received.has(index), 'duplicate delivery')
        item.received.add(index)
        item.id ??= m.ID
        check(item.id === m.ID, 'recipients disagree on message ID')
        if (item.received.size === clients) item.delivered(performance.now())
        return {}
      } catch (err) { fail(err); throw err }
    })
    await client.connect({ signal: deadline })
    const api = createClient(client)
    const credentials = { Login: 'browser' + index, Password: 'isolated-browser-test' }
    await api.Accounts.Register(credentials)
    const { Name } = await api.Accounts.Login(credentials)
    check(Name === credentials.Login, 'wrong account')
    await api.Chat.History({})
    while (client.session?.activeTransport !== transport) {
      deadline.throwIfAborted()
      await new Promise(resolve => setTimeout(resolve, 10))
    }
    const session = client.session
    check(changes.map(c => c.profile).join() === (transport === 'ws' ? 'ws' : 'ws,webrtc'), 'unexpected bootstrap')
    return { api, author: Name, channel: session.channelID, id: session.sessionID, changes, client, count: changes.length }
  }

  function assertLinks(peers) {
    for (const p of peers) {
      const s = p.client.session
      check(s && s.sessionID === p.id && s.channelID === p.channel && s.activeTransport === transport &&
        p.changes.length === p.count, 'client reconnected or changed transport')
    }
  }

  async function batch(peers, base, total) {
    const rpc = [], delivery = []
    const start = performance.now()
    // Each participant has one outstanding Send. Release the slot only after
    // the author has the result AND all participants have received the event.
    await Promise.all(peers.map(async ({ api, author }, index) => {
      for (let n = index; n < total; n += clients) {
        const op = 'op-' + (n + base)
        const item = { body: op.padEnd(128, 'x'), author, received: new Set() }
        const delivered = new Promise(resolve => { item.delivered = resolve })
        pending.set(op, item)
        const begin = performance.now()
        const message = await api.Chat.Send({ Body: item.body, OperationID: op })
        rpc.push(performance.now() - begin)
        delivery.push((await delivered) - begin)
        check(message.ID === item.id && message.Author === author && message.Body === item.body &&
          message.OperationID === op, 'bad acknowledgement')
        pending.delete(op)
      }
    }))
    const elapsed = performance.now() - start
    assertLinks(peers)
    check(!pending.size && seen.every(n => n === base + total), 'incorrect delivery count')
    const p95 = samples => samples.sort((a, b) => a - b)[Math.ceil(samples.length * 0.95) - 1]
    return { elapsed, rpcP95: p95(rpc), deliveryP95: p95(delivery), deliveries: total * clients }
  }

  async function scenario() {
    const peers = await Promise.all(Array.from({ length: clients }, (_, i) => login(i)))
    assertLinks(peers)
    await batch(peers, 0, warmup)
    return batch(peers, warmup, messages)
  }
  try {
    return await Promise.race([scenario(), failure])
  } finally {
    for (const client of connections) client.close()
  }
}

const dir = await mkdtemp(join(tmpdir(), 'seagull-browser-bench-'))
let browser
try {
  const api = fileURLToPath(new URL('../clients/apps/pwa/src/generated/api.gen.ts', import.meta.url))
  const seagull = fileURLToPath(new URL('src/channel/seagull/index.ts', sdk))
  const entry = join(dir, 'bench.ts')
  await writeFile(entry, ['export * from ' + JSON.stringify(api), 'export { SeagullChannel } from ' + JSON.stringify(seagull)].join('\n') + '\n')
  await build({
    configFile: false, logLevel: 'silent',
    resolve: { alias: { '@seagull/rpc': fileURLToPath(new URL('src/index.ts', sdk)) } },
    build: { outDir: dir, lib: { entry, formats: ['es'], fileName: () => 'api.js' } },
  })
  browser = await chromium.launch({ channel: 'chrome', headless: true })
  const page = await browser.newPage()
  page.on('console', message => {
    if (message.type() === 'error') console.error(message.text())
  })
  page.on('requestfailed', request => console.error(request.url(), request.failure()?.errorText))
  await page.route(url + '/bench-api.js', route => route.fulfill({ contentType: 'text/javascript', path: join(dir, 'api.js') }))
  // Use the test origin and the worker's build-time pin. With a configured
  // identity the server has no key discovery endpoint.
  await page.goto(url + '/bench.html')
  const result = await page.evaluate(run, { transport, key, clients, warmup, messages })
  console.log(JSON.stringify({ chrome: browser.version(), ...result }))
} finally {
  await browser?.close()
  await rm(dir, { recursive: true, force: true })
}
