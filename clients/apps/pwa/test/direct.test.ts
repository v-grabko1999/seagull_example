import assert from 'node:assert/strict'
import test from 'node:test'
import { DirectMessages, DirectReceiptError } from '../src/direct.ts'

test('a manually retried direct message keeps its operation after a lost ACK', () => {
  const sent = new DirectMessages()
  const inbox = new DirectMessages()
  sent.setSession('alice')
  inbox.setSession('bob')
  const sender = sent.current('alice')
  const recipient = inbox.current('bob')
  const operation = sender.operation('bob', 'Message')
  assert.equal(recipient.accept('alice', 'Message', operation), true)
  assert.match(sender.uncertain('bob', 'Message', operation).message, /manually/)
  assert.notEqual(sender.operation('bob', 'Different text'), operation)
  assert.notEqual(sender.operation('charlie', 'Message'), operation)
  sent.setSession('alice') // A physical channel handoff preserves the logical session.
  const retry = sent.current('alice').operation('bob', 'Message')
  assert.equal(retry, operation)
  assert.equal(recipient.accept('alice', 'Message', retry), false)
  sender.acknowledge('bob', 'Message')
  assert.notEqual(sender.operation('bob', 'Message'), operation)
})

test('a receipt rejects conflicting content from the same sender', () => {
  const inbox = new DirectMessages()
  inbox.setSession('recipient')
  const recipient = inbox.current('recipient')
  assert.equal(recipient.accept('alice', 'one', 'operation'), true)
  assert.throws(
    () => recipient.accept('alice', 'two', 'operation'),
    (error) => error instanceof DirectReceiptError && error.code === 409,
  )
  assert.equal(recipient.accept('bob', 'two', 'operation'), true)
  assert.equal(recipient.accept('alice', 'one', 'operation'), false)
})

test('direct retries and deduplication end with the logical session', () => {
  const messages = new DirectMessages()
  messages.setSession('old')
  const old = messages.current('old')
  const operation = old.operation('other', 'one')
  old.uncertain('other', 'one', operation)
  assert.ok(old.accept('other', 'incoming', 'incoming-id'))
  messages.setSession(undefined)
  assert.equal(old.signal.aborted, true)
  assert.throws(() => messages.current('old'), /session/i)
  messages.setSession('new')
  assert.throws(() => old.uncertain('other', 'one', operation), /session/i)
  const current = messages.current('new')
  assert.notEqual(current.operation('other', 'one'), operation)
  assert.ok(current.accept('other', 'incoming', 'incoming-id'))
})

test('a full inbox still acknowledges repeats of accepted operations', () => {
  const inbox = new DirectMessages()
  inbox.setSession('recipient')
  const recipient = inbox.current('recipient')
  for (let i = 0; i < 1024; i++) assert.ok(recipient.accept('alice', 'text', `operation-${i}`))
  assert.throws(
    () => recipient.accept('alice', 'text', 'overflow'),
    (error) => error instanceof DirectReceiptError && error.code === 429,
  )
  assert.equal(recipient.accept('alice', 'text', 'operation-0'), false)
})
