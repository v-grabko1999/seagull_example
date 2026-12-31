import { SeagullChannel } from '@seagull/rpc/seagull'
import { ChannelNotSentError, RpcError } from '@seagull/rpc'
import publicKey from '../../../../seagull/server.pub?raw'
import {
  RpcClient,
  bindDirectMessage,
  bindInboxReceive,
  createClient,
  type API,
} from './generated/api.gen'
import { DirectMessages, DirectReceiptError } from './direct'

type DirectAck = API['Direct.Message']['response']

export type Message = API['Chat.Send']['response'] & { Recipient?: string }
export type Connection = ReturnType<typeof createClient> & {
  close(): Promise<void>
  direct(id: string, body: string): Promise<Message>
}
export async function connect(receive: (m: Message) => void, offline: () => void): Promise<Connection> {
  const channel = new SeagullChannel({
    url: location.origin.replace(/^http/, 'ws') + '/rpc',
    serverPublicKey: publicKey.trim(),
    serverKeyID: 'seagull',
    enableWebRTC: true,
    enableResumption: false,
  })
  const direct = new DirectMessages()
  const client = new RpcClient({
    channel,
    credentials: new Uint8Array(),
    timeoutMs: 10000,
    onSession: (event) => {
      direct.setSession(event.state === 'connected' ? event.session?.sessionID : undefined)
      if (event.state === 'disconnected') offline()
    },
  })
  let sequence = 0
  const api = createClient(client)
  async function peerName(id: string) {
    const { Peers } = await api.Chat.Peers({})
    const peer = Peers?.find((entry) => entry.ID === id)
    if (!peer) throw new Error('The recipient is no longer online')
    return peer.Name
  }
  bindDirectMessage(client, async (from, { Body, OperationID }, context) => {
    const session = direct.current(context.session.sessionID)
    try {
      if (session.seen(from, Body, OperationID)) return { OperationID }
      const author = await peerName(from)
      context.signal.throwIfAborted()
      if (session.accept(from, Body, OperationID)) {
        receive({
          ID: --sequence,
          OperationID,
          Body,
          Author: author,
          Time: Date.now(),
          Recipient: client.sessionValue('user')!,
        })
      }
      return { OperationID }
    } catch (error) {
      if (error instanceof DirectReceiptError) throw new RpcError(error.code, error.message)
      throw error
    }
  })
  bindInboxReceive(client, async (message) => {
    receive(message)
    return {}
  })
  try {
    await client.connect()
  } catch (e) {
    client.close()
    throw e
  }
  return {
    ...api,
    async direct(id, body) {
      const session = direct.current(client.session?.sessionID)
      const OperationID = session.operation(id, body)
      const recipient = await peerName(id)
      const signal = AbortSignal.any([session.signal, AbortSignal.timeout(30000)])
      let result: DirectAck
      try {
        const response = await api.Direct.Message(id, { Body: body, OperationID }, signal)
        result = response.result
      } catch (error) {
        if (error instanceof RpcError || error instanceof ChannelNotSentError) throw error
        throw session.uncertain(id, body, OperationID, error)
      }
      session.signal.throwIfAborted()
      if (result?.OperationID !== OperationID) throw session.uncertain(id, body, OperationID)
      session.acknowledge(id, body)
      return {
        ID: --sequence,
        OperationID,
        Body: body.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, ''),
        Author: client.sessionValue('user')!,
        Time: Date.now(),
        Recipient: recipient,
      }
    },
    async close() {
      client.close()
    },
  }
}
