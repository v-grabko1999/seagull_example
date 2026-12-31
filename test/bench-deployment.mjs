// Linux, Node 24. CSV goes to stdout. All builds
// and identities live in isolated temporary trees with identical UI assets.
import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { cpSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, readlinkSync, renameSync, rmSync, statSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { copyIsolatedChat, isolatedEnv } from './isolated-chat.mjs'

const src = fileURLToPath(new URL('../', import.meta.url))
const rounds = Number(process.argv[2] ?? 7)
const profiles = ['chat', 'video', 'chat-video']
assert.equal(process.platform, 'linux')
assert.ok(Number.isSafeInteger(rounds) && rounds > 0)
const sandbox = mkdtempSync(join(tmpdir(), 'seagull-deploy-'))

function prepare(mode) {
  const parent = join(sandbox, mode)
  const cwd = copyIsolatedChat(src, parent)
  // Use a disposable deployment. The private key never leaves the test tree.
  // Both variants must embed exactly the same UI and initial trust anchor.
  const mono = join(sandbox, 'mono', 'seagull_example')
  if (mode === 'mono') {
    go(cwd, 'tool', 'seagull', 'key', 'reset')
    execFileSync('npm', ['--prefix', 'clients', 'ci', '--strict-peer-deps', '--no-audit', '--no-fund'], {cwd, env: isolatedEnv(cwd), timeout: 180000})
    execFileSync('npm', ['--prefix', 'clients', 'run', 'build', '-w', 'apps/pwa'], {cwd, env: isolatedEnv(cwd), timeout: 180000})
    const path = join(cwd, 'internal/service/nodes.go')
    renameSync(path, path + '.off')
  } else {
    mkdirSync(join(cwd, '.seagull'), {mode: 0o700})
    for (const file of ['seagull/server.pub', '.seagull/rpc.key', 'clients/apps/pwa/embedded/dist']) {
      const output = join(cwd, file)
      if (file.endsWith('/dist')) rmSync(output, {recursive: true, force: true})
      cpSync(join(mono, file), output, {recursive: true})
    }
  }
  return cwd
}
function go(cwd, ...args) {
  const t = performance.now()
  // Match cmd/seagull's build environment, including its module isolation.
  const env = { ...isolatedEnv(cwd), GOFLAGS: '-buildvcs=false -tags=pwa' }
  execFileSync('go', args, { cwd, env, timeout: 240000, stdio: ['ignore', 'ignore', 'inherit'] })
  return (performance.now() - t).toFixed(3)
}

async function address() {
  const s = createServer()
  s.listen(0, '127.0.0.1')
  await once(s, 'listening')
  const addr = '127.0.0.1:' + s.address().port
  await new Promise(resolve => s.close(resolve))
  return addr
}

async function stop(child) {
  if (!child.pid || child.exitCode !== null || child.signalCode !== null) return
  const exited = once(child, 'exit')
  const force = setTimeout(() => child.kill('SIGKILL'), 5000)
  try {
    child.kill('SIGTERM')
    const [code, signal] = await exited
    assert.equal(code, 0, 'unexpected exit ' + (signal || code))
  } finally { clearTimeout(force) }
}

function sample(child, path) {
  const proc = '/proc/' + child.pid
  const status = readFileSync(join(proc, 'status'), 'utf8')
  const rss = Number(/^VmRSS:\s+(\d+) kB/m.exec(status)[1])
  let fds = 0
  for (const fd of readdirSync(join(proc, 'fd'))) {
    try {
      if (readlinkSync(join(proc, 'fd', fd)) === path) fds++
    } catch (err) {
      if (err.code !== 'ENOENT') throw err
    }
  }
  assert.equal(fds, 1, 'one DB handle at readiness')
  return [rss, fds]
}

// Check the warm-up artifacts. A profile must omit unselected root
// implementations as well as excluding them from its registration table.
function checkLinkedServices(path, name, mode) {
  const symbols = execFileSync('go', ['tool', 'nm', path], { encoding: 'utf8', maxBuffer: 32 * 1024 * 1024 })
  const roots = ['Accounts', 'Bookmarks', 'Chat', 'Video']
  const expected = name === 'server' ? roots : roots.filter(service => name.split('-').includes(service.toLowerCase()))
  const linked = roots.filter(service => symbols.includes('seagull_example/internal/service.(*' + service + ').'))
  assert.deepEqual(linked, expected, 'unexpected root implementations in ' + name)
  assert.equal(symbols.includes('/cluster/nodehost/managed.Main'), name.startsWith('node-'), 'unexpected worker entry point in ' + name)
  if (mode === 'mono') {
    assert.ok(!symbols.includes('/cluster.(*Gateway).') && !symbols.includes('/cluster/nodehost.OpenCredentials'),
      'monolith links distributed routing')
  }
}

async function trial(round, mode, root) {
  const bin = join(root, 'bin')
  const cwd = mkdtempSync(join(sandbox, 'run-'))
  const db = join(cwd, 'chat.db')
  const addr = await address()
  const base = 'http://' + addr
  const children = []
  const total = go(root, 'tool', 'seagull', 'build')
  const names = mode === 'mono' ? ['server'] : ['server', ...profiles.map(p => 'node-' + p)]
  assert.deepEqual(readdirSync(bin).filter(n => n.startsWith('seagull-')).sort(), names.map(n => 'seagull-' + n).sort())
  const rows = []
  for (const name of names) {
    const target = name === 'server' ? './cmd/server' : './cmd/nodes/' + name.slice(5)
    const ms = go(root, 'build', '-o', join(cwd, name), target)
    const exe = join(bin, 'seagull-' + name)
    assert.ok(readFileSync(exe).equals(readFileSync(join(cwd, name))), 'different CLI and Go executables for ' + name)
    if (round === 0) checkLinkedServices(exe, name, mode)
    rows.push([round, mode, name, total, ms, statSync(exe).size])
  }
  try {
    for (const row of rows) {
      const name = row[2]
      const server = name === 'server'
      const args = server ? ['-addr', addr] : ['-server', base]
      if (!server) {
        const profile = name.slice(5)
        execFileSync(join(bin, 'seagull-server'), ['issue-node', '-id', 'run-' + round + '-' + profile, '-profile', profile, '-out', profile + '.json'], { cwd })
      }
      const t = performance.now()
      const child = spawn(join(bin, 'seagull-' + name), [...args, '-db', db], { cwd, stdio: ['ignore', 'ignore', 'pipe'] })
      children.push(child)
      let log = ''
      let error
      child.on('error', err => { error = err })
      child.stderr.setEncoding('utf8').on('data', chunk => { log = (log + chunk).slice(-4096) })
      while (true) {
        if (error) throw error
        if (child.exitCode !== null || child.signalCode !== null || performance.now() - t > 15000) throw Error(name + ' failed: ' + log)
        if (server && log.includes('Seagull RPC')) {
          try {
            const response = await fetch(base + '/health', { signal: AbortSignal.timeout(1500) })
            if (response.status === 204) break
          } catch {}
        }
        if (!server && log.includes('Node ready')) break
        await delay(1)
      }
      row.push((performance.now() - t).toFixed(3), ...sample(child, db))
    }
    children.forEach(c => { assert.equal(c.exitCode, null); assert.equal(c.signalCode, null) })
    assert.equal(existsSync(join(cwd, '.seagull')), false)
    assert.ok(existsSync(join(root, '.seagull/rpc.key')))
  } finally {
    const outcomes = await Promise.allSettled(children.reverse().map(stop))
    for (const result of outcomes) if (result.status === 'rejected') throw result.reason
  }
  const conn = new DatabaseSync(db, { readOnly: true })
  try { assert.equal(conn.prepare('PRAGMA integrity_check').get().integrity_check, 'ok') } finally { conn.close() }
  if (round > 0) for (const row of rows) console.log(row.join(','))
  rmSync(cwd, { recursive: true })
}

try {
  const roots = { mono: prepare('mono'), profiles: prepare('profiles') }
  console.log('round,mode,binary,cli_build_ms,go_build_ms,bytes,ready_ms,rss_KiB,db_fds')
  for (let round = 0; round <= rounds; round++) {
    const modes = round % 2 ? ['profiles', 'mono'] : ['mono', 'profiles']
    for (const mode of modes) await trial(round, mode, roots[mode])
  }
} finally { rmSync(sandbox, { recursive: true, force: true }) }
