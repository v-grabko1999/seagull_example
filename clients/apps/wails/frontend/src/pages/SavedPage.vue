<script setup lang="ts">
import { Bridge } from '../bridge'
import { useChat } from '../stores/chat'
const chat = useChat()
const date = new Intl.DateTimeFormat('en', { dateStyle: 'short', timeStyle: 'short' })
</script>
<template>
  <section class="feed">
    <div class="empty" v-if="!chat.view?.Saved?.length">
      <v-icon size="40">mdi-bookmark-outline</v-icon>
      <h2>Your bookmarks will appear here</h2>
      Use the bookmark button next to a message in the public chat.
    </div>
    <article v-for="m in chat.view?.Saved" :key="m.ID">
      <div>
        <strong>{{ m.Author }}</strong
        ><time>{{ date.format(m.Time) }}</time>
        <p>{{ m.Body }}</p>
      </div>
      <v-btn
        icon="mdi-bookmark-remove-outline"
        aria-label="Remove bookmark"
        title="Remove bookmark"
        variant="text"
        :disabled="chat.busy"
        @click="chat.run(() => Bridge.RemoveBookmark(m.ID))"
      />
    </article>
  </section>
</template>
