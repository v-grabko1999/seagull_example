<script setup lang="ts">
import { ref } from 'vue'
import { useChat } from '../stores/chat'
import DefaultLayout from '../layouts/DefaultLayout.vue'
import MessageList from '../components/MessageList.vue'
import { useNetwork } from '../composables/useNetwork'

const chat = useChat()
const offline = useNetwork()
const draft = ref('')
async function send() {
  const text = draft.value
  if ((await chat.send(text)) && draft.value === text) draft.value = ''
}
</script>
<template>
  <DefaultLayout>
    <div class="audience">
      <label for="target">To</label>
      <select id="target" v-model="chat.recipient" :disabled="chat.busy" @focus="chat.refresh()">
        <option value="">Everyone in the chat</option>
        <option
          v-if="chat.recipient && !chat.peers.some((p) => p.ID === chat.recipient)"
          :value="chat.recipient"
          disabled
        >
          Session ended
        </option>
        <option v-for="p in chat.peers" :key="p.ID" :value="p.ID">
          {{ p.Name }} · {{ p.ID.slice(0, 4) }}
        </option>
      </select>
      <v-btn
        icon="mdi-refresh"
        variant="text"
        title="Refresh list"
        aria-label="Refresh list"
        :disabled="chat.busy"
        @click="chat.refresh()"
      />
    </div>
    <MessageList />
    <div v-if="offline || chat.error" role="alert">{{ offline ? 'You are offline' : chat.error }}</div>
    <form class="composer" @submit.prevent="send">
      <input
        v-model="draft"
        :placeholder="chat.recipient ? 'Direct message…' : 'Message…'"
        aria-label="Message"
        autocomplete="off"
        maxlength="1000"
      />
      <v-btn
        type="submit"
        icon="mdi-send"
        aria-label="Send"
        :loading="chat.busy"
        :disabled="!draft.trim() || offline"
        color="primary"
        flat
      />
    </form>
  </DefaultLayout>
</template>
