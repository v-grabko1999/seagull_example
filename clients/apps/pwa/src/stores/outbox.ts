// An unacknowledged room message belongs to one user and one draft.
export class Outbox {
  private pending?: { user: string; Body: string; OperationID: string }

  forUser(user: string) {
    if (this.pending && this.pending.user !== user) this.pending = undefined
  }

  request(user: string, body: string) {
    if (!this.pending || this.pending.user !== user || this.pending.Body !== body) {
      this.pending = { user, Body: body, OperationID: crypto.randomUUID() }
    }
    return { Body: this.pending.Body, OperationID: this.pending.OperationID }
  }

  clear() {
    this.pending = undefined
  }
}
