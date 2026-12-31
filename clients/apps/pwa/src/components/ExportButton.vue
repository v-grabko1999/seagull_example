<script setup lang="ts">
import { ref } from 'vue'
import { useChat } from '../stores/chat'
const chat = useChat()
const notice = ref('')
async function download() {
  const result = await chat.transcript()
  if (!result) return
  const link = document.createElement('a')
  link.href = URL.createObjectURL(result.file)
  link.download = 'seagull.jsonl'
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 10000)
  notice.value = 'Messages exported ' + result.count
}
</script>
<template>
  <v-btn
    icon="mdi-download-outline"
    variant="text"
    :loading="chat.exporting"
    title="Download public room history as JSONL"
    aria-label="Download history"
    @click="download"
  />
  <v-snackbar :model-value="!!notice" :timeout="3000" @update:model-value="notice = ''">{{
    notice
  }}</v-snackbar>
</template>
