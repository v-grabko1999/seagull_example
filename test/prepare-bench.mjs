// Build both sides of the benchmark from a disposable project and one fresh pin.
import { execFileSync } from 'node:child_process'
import { mkdirSync, realpathSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { copyIsolatedChat, isolatedEnv } from './isolated-chat.mjs'

const nodeOnly = process.argv.length === 4 && process.argv[3] === '--node-only'
if (process.argv.length !== 3 && !nodeOnly) throw new Error('usage: node test/prepare-bench.mjs TEMP_PARENT [--node-only]')
const source = fileURLToPath(new URL('../', import.meta.url))
const parent = realpathSync(resolve(process.argv[2]))
const fromTemp = relative(realpathSync('/tmp'), parent)
if (!fromTemp || fromTemp === '..' || fromTemp.startsWith('../')) throw new Error('TEMP_PARENT must be a private directory under /tmp')
const root = copyIsolatedChat(source, parent, {tests: !nodeOnly})
const env = isolatedEnv(root)
const run = args => execFileSync('go', args, {cwd: root, env, timeout: 300000, stdio: 'inherit'})
run(['tool', 'seagull', 'key', 'reset'])
run(['tool', 'seagull', 'generate'])
mkdirSync(join(root, 'bin'), {recursive: true})
if (!nodeOnly) run(['test', '-c', '-o', join(root, 'bin/client.test'), './test/integration'])
run(['build', '-o', join(root, 'bin/seagull-node-chat'), './cmd/nodes/chat'])
