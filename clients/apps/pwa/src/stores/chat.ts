import { defineStore } from 'pinia'
import { ConnectionError, RpcError, SessionResetError, TimeoutError } from '@seagull/rpc'
import { device } from '../device'
import { ref } from 'vue'
import { connect, type Connection, type Message } from '../transport'
import type { API } from '../generated/api.gen'
import { Outbox } from './outbox'

type DisplayMessage = Omit<Message, 'ID' | 'Time'> & { ID: number; Time: number }
const rpcDeadlineExceeded = 408

export const useChat = defineStore('chat', () => {
  const name = ref(''),
    messages = ref<DisplayMessage[]>([]),
    error = ref(''),
    busy = ref(false)
  const peers = ref<NonNullable<API['Chat.Peers']['response']['Peers']>>([])
  const recipient = ref('')
  async function refresh() {
    const c = link
    if (!c || !name.value) return
    try {
      const list = await c.Chat.Peers({})
      if (c === link) peers.value = list.Peers ?? []
    } catch (e) {
      if (c === link) error.value = e instanceof Error ? e.message : String(e)
    }
  }
  let link: Connection | undefined
  let generation = 0
  const pending = new Outbox()
  let loggingOut = false
  let offlineDuringLogout = false
  function receive(msg: Message) {
    const m = { ...msg, ID: Number(msg.ID), Time: Number(msg.Time) }
    if (!Number.isSafeInteger(m.ID) || !Number.isSafeInteger(m.Time)) {
      error.value = 'The message ID or time cannot be represented exactly'
      return
    }
    if (messages.value.some((x) => x.ID === m.ID)) return
    messages.value = [...messages.value, m].sort((a, b) => a.Time - b.Time || a.ID - b.ID).slice(-100)
  }
  let retry: number | undefined
  function reconnect() {
    window.clearTimeout(retry)
    retry = window.setTimeout(() => void restore(), 3000)
  }
  async function disconnect(reason = '') {
    generation++
    const old = link
    link = undefined
    name.value = ''
    messages.value = []
    peers.value = []
    recipient.value = ''
    error.value = reason
    await old?.close()
  }
  async function logout(all = false) {
    if (busy.value || !link) return
    busy.value = true
    window.clearTimeout(retry)
    loggingOut = true
    offlineDuringLogout = false
    try {
      let warning = ''
      try {
        await link.Accounts.Logout({ All: all })
      } catch (e) {
        if (e instanceof RpcError && e.resetError) {
          warning = e.message
        } else if (!(e instanceof SessionResetError)) {
          const uncertain = e instanceof RpcError
            ? e.code === rpcDeadlineExceeded
            : e instanceof TimeoutError || e instanceof ConnectionError || offlineDuringLogout
          if (!uncertain) throw e
          const scope = all ? 'sign-out on all devices' : 'sign-out'
          warning = `Signed out of this window. The server did not confirm ${scope}.`
        }
      }
      offlineDuringLogout = false
      pending.clear()
      await disconnect()
      try {
        await device('clear')
      } catch {
        warning = [warning, 'Could not clear the remembered sign-in. This tab will stay signed out.'].filter(Boolean).join(' ')
      }
      error.value = warning
    } catch (e) {
      const reason = e instanceof Error ? e.message : String(e)
      if (offlineDuringLogout) {
        await disconnect(reason)
        reconnect()
      } else error.value = reason
    } finally {
      loggingOut = false
      busy.value = false
    }
  }

  function login(credentials: API['Accounts.Login']['request'], register: boolean) {
    return enter({ credentials, register })
  }
  function restore() {
    return enter()
  }
  async function enter(input?: { credentials: API['Accounts.Login']['request']; register: boolean }) {
    if (busy.value || name.value) return
    window.clearTimeout(retry)
    busy.value = true
    try {
      await disconnect()
      const id = generation
      const code = input ? '' : await device('restore')
      if (!input && !code) return
      const current = await connect(
        (m) => {
          if (id === generation) receive(m)
        },
        () => {
          if (id !== generation) return
          if (loggingOut) {
            offlineDuringLogout = true
            return
          }
          void disconnect('Connection lost.')
          reconnect()
        },
      )
      if (id !== generation) {
        await current.close()
        return
      }
      link = current
      if (input?.register) await current.Accounts.Register(input.credentials)
      const profile = input
        ? await current.Accounts.Login(input.credentials)
        : await current.Accounts.Resume({ Ticket: code })
      if (id !== generation) return
      const history = await current.Chat.History({}).catch((cause) => {
        throw new Error('Could not load the room history. Sign in again to open the chat.', { cause })
      })
      if (id !== generation) return
      if (input) await device('save', profile.Ticket)
      if (id !== generation) return
      pending.forUser(profile.Name)
      history.Messages?.forEach(receive)
      name.value = profile.Name
      await refresh()
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e)
      await disconnect(
        /fetch|network|connect|dial tcp/i.test(msg) ? 'The server is unavailable. Check your connection.' : msg,
      )
      if (!input) reconnect()
    } finally {
      busy.value = false
    }
  }
  async function send(body: string) {
    if (!link || busy.value || !body.trim()) return false
    busy.value = true
    error.value = ''
    const id = generation
    try {
      if (recipient.value) {
        const m = await link.direct(recipient.value, body)
        if (id !== generation) return false
        receive(m)
        return true
      }
      const op = pending.request(name.value, body)
      const message = await link.Chat.Send(op)
      if (id !== generation) return false
      if (message.OperationID !== op.OperationID) throw new Error('The acknowledgment does not match the operation')
      pending.clear()
      receive(message)
      return true
    } catch (e) {
      if (id === generation) error.value = e instanceof Error ? e.message : String(e)
      return false
    } finally {
      busy.value = false
    }
  }
  function openVideo(signal: AbortSignal) {
    if (!link) throw new Error('No connection')
    return link.Video.Play({}, signal)
  }

  const exporting = ref(false)
  async function transcript() {
    const current = link
    if (!current || exporting.value) return
    exporting.value = true
    error.value = ''
    try {
      const stream = await current.Chat.Export({}, AbortSignal.timeout(30000))
      try {
        await stream.closeWrite()
        const chunks: BlobPart[] = []
        for (;;) {
          const chunk = await stream.read()
          if (chunk === null) break
          chunks.push(new Uint8Array(chunk))
        }
        const { Count } = await stream.result()
        if (link !== current) return
        return { count: Count, file: new Blob(chunks, { type: 'application/x-ndjson' }) }
      } finally {
        stream.close()
      }
    } catch (e) {
      if (link === current) error.value = e instanceof Error ? e.message : String(e)
    } finally {
      exporting.value = false
    }
  }

  return {
    openVideo,
    transcript,
    exporting,
    peers,
    recipient,
    refresh,
    name,
    messages,
    error,
    busy,
    login,
    restore,
    logout,
    send,
  }
})
