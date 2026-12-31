<script setup lang="ts">
import logo from '@app/shared/assets/logo.svg'
import brand from '@app/shared/data/app.json'
import VideoPlayer from '../components/VideoPlayer.vue'
import { ref } from 'vue'
import ThemeSwitch from '@app/shared/src/components/ThemeSwitch.vue'
import ExportButton from '../components/ExportButton.vue'
import { useChat } from '../stores/chat'
const chat = useChat()
const playing = ref(false)
const confirmLogout = ref(false)
function revoke() {
  confirmLogout.value = true
}
</script>
<template>
  <div class="room">
    <header>
      <img :src="logo" width="44" :alt="brand.name" />
      <div class="identity">
        <strong>Public chat</strong><small>{{ chat.name }}</small>
      </div>
      <v-btn icon="mdi-play-box-outline" variant="text" aria-label="Video player" title="Video player"
        :aria-pressed="playing" @click="playing = !playing" />
      <ExportButton />
      <ThemeSwitch />
      <v-btn :disabled="chat.busy" icon="mdi-devices" variant="text" aria-label="Sign out on all devices"
        title="Sign out on all devices" @click="revoke" />
      <v-btn :disabled="chat.busy" icon="mdi-logout" variant="text" aria-label="Sign out"
        title="Sign out" @click="chat.logout()" />
    </header>
    <VideoPlayer v-if="playing" @close="playing = false" />
    <slot />
  </div>
  <v-dialog v-model="confirmLogout" max-width="420">
    <v-card title="Sign out on all devices?" text="Each device will require the password the next time you sign in.">
      <v-card-actions>
        <v-btn @click="confirmLogout = false">Cancel</v-btn>
        <v-btn color="error" @click="confirmLogout = false; chat.logout(true)">Revoke access</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
