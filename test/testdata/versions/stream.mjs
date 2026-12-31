// Each SDK/server/size tuple runs in a fresh process to isolate SDK globals.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { createInterface } from 'node:readline'
import { pathToFileURL } from 'node:url'

const [, , sdk, fixture, sizes] = process.argv
// Historical snapshots expose their own constructor. This adapter lives only
// in the cross-generation fixture. No runtime package uses the retired API.
const library = await import(pathToFileURL(sdk))
const { RpcClient = library.CryptoRpcClient, SeagullChannel } = library
const server = spawn(fixture, [''], { stdio: ['ignore', 'pipe', 'ignore'] })
const lines = createInterface({ input: server.stdout })
let client
try {
  const [line] = await once(lines, 'line', { signal: AbortSignal.timeout(8000) })
  const meta = JSON.parse(line)
  const options = {url: meta.url, serverPublicKey: meta.pub, serverKeyID: 'fixture'}
  const credentials = new TextEncoder().encode('fixture-token')
  client = SeagullChannel
    ? new RpcClient({channel: new SeagullChannel(options), credentials})
    : new RpcClient({...options, credentials})
  await client.connect()
  const id = client.session.sessionID
  const args = { Value: 'між версіями' }
  const echo = 'TestService.Echo'
  assert.equal((await client.call(echo, args)).Value, args.Value)
  const batch = await client.callBatch([{ method: echo, args }, { method: echo, args }])
  assert.deepEqual(batch.map(r => r.result.Value), [args.Value, args.Value])
  for (const n of JSON.parse(sizes)) {
    const stream = await client.openStream('TestService.Stream')
    await stream.write(new Uint8Array(n))
    assert.equal(Number((await stream.result()).Size), n)
  }
  await assert.rejects(client.call('TestService.Delay', { Milliseconds: 120, Value: 'late' }, { timeoutMs: 20 }))
  assert.equal((await client.call(echo, args)).Value, args.Value)
  assert.equal(client.session.sessionID, id)
} finally {
  client?.close()
  lines.close()
  if (!server.signalCode && server.exitCode === null) {
    const done = once(server, 'exit')
    server.kill('SIGTERM')
    await done
  }
}
