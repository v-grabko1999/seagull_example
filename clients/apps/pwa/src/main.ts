import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { vuetify } from '@app/shared/src/plugins/vuetify'
import { router } from './router'
import App from './App.vue'
import './assets/main.css'

createApp(App).use(createPinia()).use(vuetify).use(router).mount('#app')

if ('serviceWorker' in navigator && import.meta.env.PROD) {
  navigator.serviceWorker.register('/sw.js').catch(console.error)
}
