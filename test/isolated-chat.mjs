// Create a disposable source tree. Never copy private state or build output.
import { cpSync, lstatSync, mkdirSync, symlinkSync } from 'node:fs'
import { basename, join } from 'node:path'

export function copyIsolatedChat(source, parent, options = {}) {
  const root = join(parent, 'seagull_example')
  mkdirSync(parent, { recursive: true })
  // Refuse an existing target rather than merging into anyone else's files.
  mkdirSync(root)
  for (const name of ['seagull-rpc', 'seagull-rpc-ts']) {
    symlinkSync(join(source, '..', name), join(parent, name), 'dir')
  }
  const excluded = new Set(['node_modules', '.seagull', '.git', 'dist', 'bin', 'coverage', 'artifacts', '.cache', '.npmrc', '.netrc', '.secrets'])
  const include = path => {
    const name = basename(path)
    return !excluded.has(name) && !name.startsWith('.env') &&
      !/\.(?:key|pem|p12|pfx|ticket|sqlite|sqlite3|db|node\.json)$/i.test(name) &&
      !lstatSync(path).isSymbolicLink()
  }
  for (const name of ['go.mod', 'go.sum', 'Makefile', 'internal', 'cmd', 'clients', 'contracts', 'seagull']) {
    cpSync(join(source, name), join(root, name), {recursive: true, filter: include})
  }
  if (options.tests) {
    mkdirSync(join(root, 'test'), {recursive: true})
    for (const name of ['integration', 'testkit']) {
      cpSync(join(source, 'test', name), join(root, 'test', name), {recursive: true, filter: include})
    }
  }
  return root
}

// npm is confined to the copied workspace and does not read user npm config.
export function isolatedEnv(root) {
  const env = {...process.env}
  for (const name of Object.keys(env)) {
    if (/^(?:npm_config_.*|node_auth_token|npm_token|node_options)$/i.test(name)) delete env[name]
  }
  Object.assign(env, {GOWORK: 'off', GOFLAGS: '-buildvcs=false', NPM_CONFIG_PREFER_OFFLINE: 'true', NPM_CONFIG_USERCONFIG: '/dev/null', NPM_CONFIG_GLOBALCONFIG: join(root, '.isolated-npm-global')})
  return env
}
