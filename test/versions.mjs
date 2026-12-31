// node test/versions.mjs [WORKSPACE ...]
// Defaults to this checkout. Each explicit root contains three sibling
// modules of a wire-compatible generation. Historical code stays in overlays.
// Only temporary overlays and compiled outputs are written.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const current = fileURLToPath(new URL('../../', import.meta.url))
const testdata = fileURLToPath(new URL('./testdata/versions/', import.meta.url))
const driver = join(current, 'seagull-rpc-ts')
const dir = mkdtempSync(join(tmpdir(), 'seagull-versions-'))
const go = (cwd, ...args) => execFileSync('go', args, {
  cwd, timeout: 240000, env: { ...process.env, GOWORK: 'off', GOFLAGS: '-mod=readonly' }
})

function build(workspace, index) {
  const name = 'G' + (index + 1)
  const out = join(dir, name)
  const app = join(workspace, 'seagull_example')
  const sdk = join(workspace, 'seagull-rpc-ts')
  mkdirSync(out)
  const binary = join(out, 'client.test')
  const fixture = join(out, 'fixture')
  const overlay = join(out, 'overlay.json')
  const legacy = existsSync(join(app, 'internal/client'))
  const imports = go(app, 'list', '-f', '{{range .Imports}}{{println .}}{{end}}',
    legacy ? './internal/client' : './test/testkit')
  const clients = imports.toString().split('\n').filter(path => /(^|\/)seagull-rpc\//.test(path) && path.endsWith('/client'))
  assert.equal(clients.length, 1, 'expected a single RPC client dependency in ' + app)
  const pkg = legacy ? 'internal/client' : 'test/integration'
  const files = {}
  for (const kind of ['client', legacy ? 'legacy' : 'local']) {
    const path = join(app, pkg, 'cross_' + kind + '_test.go')
    assert.ok(!existsSync(path), 'unexpected overlay target ' + path)
    const source = join(testdata, kind + '_test.go')
    let text = readFileSync(source, 'utf8')
    if (legacy && kind === 'client') text = text.replace(/^package integration\b/, 'package client')
    const moduleName = go(app, 'list', '-m', '-f', '{{.Path}}').toString().trim()
    text = text.replaceAll('"github.com/v-grabko1999/seagull_example/', '"' + moduleName + '/')
    text = text.replace('"github.com/v-grabko1999/seagull-rpc/client"', JSON.stringify(clients[0]))
    files[path] = join(out, 'cross_' + kind + '_test.go')
    writeFileSync(files[path], text)
  }
  writeFileSync(overlay, JSON.stringify({ Replace: files }))
  go(app, 'test', '-c', '-overlay=' + overlay, '-o', binary, './' + pkg)
  go(sdk, 'build', '-o', fixture, './test/fixture/main.go')
  const sameLock = readFileSync(join(sdk, 'package-lock.json')).equals(readFileSync(join(driver, 'package-lock.json')))
  const tools = join(sameLock ? driver : sdk, 'node_modules')
  assert.ok(existsSync(join(tools, '.bin/tsc')), 'Install the matching SDK dependencies for ' + sdk)
  for (const name of ['src', 'package.json', 'tsconfig.json']) cpSync(join(sdk, name), join(out, name), { recursive: true })
  symlinkSync(tools, join(out, 'node_modules'))
  execFileSync(join(tools, '.bin/tsc'), ['-p', 'tsconfig.json'], { cwd: out, timeout: 120000, stdio: 'inherit' })
  const entry = existsSync(join(out, 'dist/browser.js')) ? 'browser.js' : 'index.js'
  return { name, binary, fixture, library: join(out, 'dist', entry) }
}

try {
  const roots = process.argv.slice(2).map(path => resolve(path))
  const builds = (roots.length ? roots : [current]).map(build)
  for (const server of builds) {
    for (const client of builds) {
      const pair = 'client=' + client.name + ' server=' + server.name
      execFileSync(server.binary, ['-test.run=^TestCrossServer$', '-test.count=2', '-test.timeout=100s'], {
        cwd: dir, timeout: 120000, env: { ...process.env, VERSION_CLIENT: client.binary }
      })
      console.log('PASS Go', pair, 'x2')
      for (const sizes of [[11, 33000, 17], [11, 15, 17], [33000, 11], [11, 16384, 17001]]) {
        execFileSync(process.execPath, [join(testdata, 'stream.mjs'), client.library, server.fixture, JSON.stringify(sizes)], {
          cwd: dir, timeout: 30000
        })
        console.log('PASS TS', pair, sizes.join(','))
      }
    }
  }
} finally { rmSync(dir, { recursive: true, force: true }) }
