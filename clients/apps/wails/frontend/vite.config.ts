import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import vuetify, { transformAssetUrls } from 'vite-plugin-vuetify'

export default defineConfig({
  plugins: [
    vue({ template: { transformAssetUrls } }),
    vuetify({ autoImport: true }),
  ],
  build: { license: { fileName: 'THIRD_PARTY_NOTICES.md' }, outDir: 'embedded/dist', target: 'es2022' },
})
