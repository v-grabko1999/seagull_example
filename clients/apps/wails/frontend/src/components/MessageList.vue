<script setup lang="ts">
import { ref, watch, onMounted } from 'vue'
import { Bridge } from '../bridge'
import { useChat } from '../stores/chat'
const chat = useChat()
const feed = ref<HTMLElement>()
const saved = ref(false)
const clock = new Intl.DateTimeFormat('en', { hour: '2-digit', minute: '2-digit' })
async function save(id: number) {
  saved.value = await chat.run(() => Bridge.SaveMessage(id))
}
function scroll() {
  if (feed.value) feed.value.scrollTop = feed.value.scrollHeight
}
onMounted(scroll)
watch(() => chat.view?.Messages?.at(-1)?.ID, scroll, { flush: 'post' })
</script>
<template>
  <div id="messages" class="feed" ref="feed" role="log">
    <div v-if="!chat.view?.Messages?.length" class="empty">Write the first message</div>
    <article v-for="m in chat.view?.Messages" :key="m.ID" :class="{ mine: m.Mine }">
      <div>
        <strong>{{ m.Author }}</strong>
        <span v-if="m.Recipient"> → {{ m.Recipient }} · direct</span>
        <time>{{ clock.format(m.Time) }}</time>
        <p>{{ m.Body }}</p>
      </div>
      <v-btn
        v-if="m.CanSave"
        aria-label="Save"
        title="Save"
        icon="mdi-bookmark-plus-outline"
        variant="text"
        size="small"
        :disabled="chat.busy"
        @click="save(m.ID)"
      />
    </article>
  </div>
  <v-snackbar v-model="saved" timeout="2400">Message saved</v-snackbar>
</template>
