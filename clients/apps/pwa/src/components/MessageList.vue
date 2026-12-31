<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useChat } from '../stores/chat'
const chat = useChat()
const time = new Intl.DateTimeFormat('en', { hour: '2-digit', minute: '2-digit' })
const feed = ref<HTMLElement>()
function scroll() {
  if (feed.value) feed.value.scrollTop = feed.value.scrollHeight
}
onMounted(scroll)
watch(() => chat.messages, scroll, { flush: 'post' })
</script>
<template>
  <section ref="feed" role="log" aria-label="Message">
    <div v-if="!chat.messages.length" class="empty">
      <v-icon size="40">mdi-message-outline</v-icon>
      <h2>No messages yet</h2>
      Write the first message
    </div>
    <article v-for="m in chat.messages" :key="m.ID" :class="{ mine: m.Author === chat.name }">
      <b>{{ m.Author }}</b><span v-if="m.Recipient" class="address">
        → {{ m.Recipient }} · direct</span
      >
      <time>{{ time.format(m.Time) }}</time>
      <div>{{ m.Body }}</div>
    </article>
  </section>
</template>
