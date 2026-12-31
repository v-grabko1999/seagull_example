import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import vuetify, { transformAssetUrls } from 'vite-plugin-vuetify'
import { resolve } from 'node:path'
import { randomUUID } from 'node:crypto'
import { readFile, writeFile, readdir } from 'node:fs/promises'

const root = import.meta.dirname
const dist = resolve(root, 'embedded/dist')
const deps = [
  '@bokuweb/zstd-wasm',
  '@msgpack/msgpack',
  '@noble/hashes',
  '@noble/post-quantum',
  'p-memoize',
]

export default defineConfig(() => {
  return {
    plugins: [
      vue({ template: { transformAssetUrls } }),
      vuetify({ autoImport: true }),
      {
        name: 'seagull-pwa',
        apply: 'build' as const,
        async closeBundle() {
          const assets = (await readdir(resolve(dist, 'assets'))).map((x) => '/assets/' + x)
          const worker = await readFile(resolve(root, 'sw.js'), 'utf8')
          await writeFile(
            resolve(dist, 'sw.js'),
            worker.replace('__VERSION__', randomUUID()).replace('[/* ASSETS */]', () => JSON.stringify(assets)),
          )
        },
      },
    ],
    resolve: {
      alias: {
        '@seagull/rpc/seagull': resolve(root, '../../../../seagull-rpc-ts/src/channel/seagull/index.ts'),
        '@seagull/rpc': resolve(root, '../../../../seagull-rpc-ts/src/index.ts'),
        ...Object.fromEntries(deps.map((d) => [d, resolve(root, '../../node_modules', d)])),
      },
    },
    build: { license: { fileName: 'THIRD_PARTY_NOTICES.md' }, outDir: dist, emptyOutDir: true, target: 'es2022' },
  }
})
