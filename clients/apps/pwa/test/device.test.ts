import assert from 'node:assert/strict'
import test from 'node:test'
import { device } from '../src/device.ts'

test('failed cookie removal suppresses automatic sign-in until an explicit sign-in succeeds', async (t) => {
  const entries = new Map<string, string>()
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (key: string) => entries.get(key) ?? null,
      setItem: (key: string, value: string) => entries.set(key, value),
      removeItem: (key: string) => entries.delete(key),
    },
  })
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'localStorage', previous)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  })
  let reconnects = 0
  let saveWorks = false
  t.mock.method(globalThis, 'fetch', async (path: string) => {
    if (path === '/auth/clear') throw new Error('offline')
    if (path === '/auth/save') return new Response(null, { status: saveWorks ? 204 : 503 })
    assert.equal(path, '/auth/restore')
    reconnects++
    return new Response('test-ticket')
  })
  assert.equal(await device('restore'), 'test-ticket')
  await assert.rejects(device('clear'), /offline/)
  assert.equal(await device('restore'), '')
  const { device: reloadedDevice } = await import(new URL('../src/device.ts?reload', import.meta.url).href) as typeof import('../src/device.ts')
  assert.equal(await reloadedDevice('restore'), '')
  await assert.rejects(reloadedDevice('save', 'replacement-ticket'))
  assert.equal(await reloadedDevice('restore'), '')
  assert.equal(reconnects, 1)
  saveWorks = true
  await reloadedDevice('save', 'replacement-ticket')
  assert.equal(await reloadedDevice('restore'), 'test-ticket')
  assert.equal(reconnects, 2)
})
