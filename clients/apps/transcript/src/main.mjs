// Node.js 24. The public API contains Accounts.Login and Chat.Export only.
import { once } from 'node:events'
import { readFile } from 'node:fs/promises'
import { stdin, stdout } from 'node:process'
import { createInterface } from 'node:readline'
import { RpcClient, createClient } from './generated/api.gen.js'
import { SeagullChannel } from './generated/seagull.js'

async function run(login, origin = 'http://127.0.0.1:8787') {
  if (!login || stdin.isTTY) throw new Error('Pass the name as an argument and the password through stdin.')
  let password
  for await (const line of createInterface({ input: stdin })) {
    password = line
    break
  }
  if (!password) throw new Error('A password is required')
  const endpoint = new URL(origin)
  if (
    endpoint.protocol !== 'https:' &&
    !(endpoint.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(endpoint.hostname))
  ) {
    throw new Error('A remote server requires HTTPS')
  }
  const signal = AbortSignal.timeout(30_000)
  const key = await readFile(new URL('../../../../seagull/server.pub', import.meta.url), 'utf8')
  const url = new URL('/rpc', origin)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  const channel = new SeagullChannel({
    url: url.href,
    serverKeyID: 'seagull',
    serverPublicKey: key.trim(),
    enableResumption: false,
  })
  const connection = new RpcClient({ channel, credentials: new Uint8Array() })
  try {
    await connection.connect({ signal })
    const api = createClient(connection)
    await api.Accounts.Login({ Login: login, Password: password })
    const stream = await api.Chat.Export({}, signal)
    try {
      await stream.closeWrite()
      for (;;) {
        const block = await stream.read()
        if (block === null) break
        if (!stdout.write(block)) await once(stdout, 'drain')
      }
      const { Count } = await stream.result()
      console.error('Messages exported', Count)
    } finally {
      stream.close()
    }
  } finally {
    connection.close()
  }
}

run(process.argv[2], process.argv[3]).catch((error) => {
  console.error(error.message)
  process.exitCode = 1
})
