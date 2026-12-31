<script setup lang="ts">
import { ref } from 'vue'
import { Bridge } from '../bridge'
import { useChat } from '../stores/chat'
import MessageList from '../components/MessageList.vue'

const chat = useChat()
const recipient = ref('')
const draft = ref('')
async function submit() {
  const text = draft.value
  if ((await chat.run(() => Bridge.Send(recipient.value, text))) && draft.value === text)
    draft.value = ''
}
</script>
<template>
  <section id="room">
    <label class="audience"
      >To
      <select id="target" v-model="recipient" :disabled="chat.busy">
        <option value="">Everyone in the chat</option>
        <option
          v-if="recipient && !chat.view?.Recipients?.some((p) => p.ID === recipient)"
          :value="recipient"
          disabled
        >
          Session ended
        </option>
        <option v-for="p in chat.view?.Recipients" :key="p.ID" :value="p.ID">
          {{ p.Name }} · {{ p.ID.slice(0, 4) }}
        </option>
      </select>
    </label>
    <MessageList />
    <form class="composer" @submit.prevent="submit">
      <input
        id="body"
        v-model="draft"
        autocomplete="off"
        maxlength="1000"
        autofocus
        :placeholder="recipient ? 'Direct message…' : 'Message…'"
        aria-label="Message"
      />
      <v-btn
        type="submit"
        icon="mdi-send"
        color="primary"
        aria-label="Send"
        :loading="chat.busy"
        :disabled="!draft.trim()"
        flat
      />
    </form>
  </section>
</template>
