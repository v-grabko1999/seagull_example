<script setup lang="ts">
import { watch } from 'vue'
import { useRouter } from 'vue-router'
import { useChat } from './stores/chat'
import { usePreferences } from '@app/shared/src/stores/preferences'

const router = useRouter()
const preferences = usePreferences()
const chat = useChat()
void chat.restore()
watch(
  () => chat.name,
  (name) => {
    void router.replace(name ? '/room' : '/')
  },
)
</script>

<template>
  <v-app :theme="preferences.dark ? 'dark' : 'light'">
    <v-main><router-view /></v-main>
  </v-app>
</template>
