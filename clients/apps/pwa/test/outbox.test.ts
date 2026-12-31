import assert from 'node:assert/strict'
import { Outbox } from '../src/stores/outbox.ts'

{
  const outbox = new Outbox()
  const first = outbox.request('one', 'draft')
  // The first request committed, but its response was lost.
  const committed = new Set([first.OperationID])
  outbox.forUser('one')
  const retry = outbox.request('one', 'draft')
  assert.deepEqual(retry, first)
  committed.add(retry.OperationID)
  assert.equal(committed.size, 1)
  const changed = outbox.request('one', 'new draft')
  assert.notEqual(changed.OperationID, first.OperationID)
  outbox.forUser('two')
  assert.notEqual(outbox.request('two', 'new draft').OperationID, changed.OperationID)
  const next = outbox.request('two', 'new draft')
  outbox.clear()
  assert.notEqual(outbox.request('two', 'new draft').OperationID, next.OperationID)
}
