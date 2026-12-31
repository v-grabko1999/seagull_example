const maxPendingDirect = 32
const maxDirectReceipts = 1024
const sessionEnded = 'The direct chat session has ended'

export class DirectReceiptError extends Error {
  readonly code: number

  constructor(code: number, message: string) {
    super(message)
    this.code = code
  }
}

class DirectSession {
  readonly id: string
  private readonly pending = new Map<string, string>()
  private readonly receipts = new Map<string, string>()
  private readonly lifetime = new AbortController()
  readonly signal = this.lifetime.signal

  constructor(id: string) {
    this.id = id
  }

  close() {
    this.lifetime.abort(new Error(sessionEnded))
    this.pending.clear()
    this.receipts.clear()
  }

  operation(recipient: string, body: string) {
    this.signal.throwIfAborted()
    const pending = this.pending.get(JSON.stringify([recipient, body]))
    if (pending) return pending
    if (this.pending.size >= maxPendingDirect) {
      throw new Error('Too many unconfirmed direct messages. Retry one of them or sign in again.')
    }
    return crypto.randomUUID()
  }

  uncertain(recipient: string, body: string, operation: string, cause?: unknown) {
    this.signal.throwIfAborted()
    this.pending.set(JSON.stringify([recipient, body]), operation)
    return new Error(
      'Direct message delivery was not confirmed. You can manually resend the same text to the same recipient in this session.',
      { cause },
    )
  }

  acknowledge(recipient: string, body: string) {
    this.pending.delete(JSON.stringify([recipient, body]))
  }

  seen(sender: string, body: string, operation: string) {
    this.signal.throwIfAborted()
    const previous = this.receipts.get(JSON.stringify([sender, operation]))
    if (previous !== undefined) {
      if (previous !== body) {
        throw new DirectReceiptError(409, 'This direct message ID was already used with different text')
      }
      return true
    }
    if (this.receipts.size >= maxDirectReceipts) {
      throw new DirectReceiptError(429, 'The recipient has reached the direct message limit for this session and needs to sign in again.')
    }
    return false
  }

  accept(sender: string, body: string, operation: string) {
    if (this.seen(sender, body, operation)) return false
    this.receipts.set(JSON.stringify([sender, operation]), body)
    return true
  }
}

export class DirectMessages {
  private session: DirectSession | undefined

  setSession(id?: string) {
    if (this.session?.id === id) return
    this.session?.close()
    this.session = id === undefined ? undefined : new DirectSession(id)
  }

  current(id?: string) {
    if (!this.session || id !== this.session.id) throw new Error(sessionEnded)
    return this.session
  }
}
