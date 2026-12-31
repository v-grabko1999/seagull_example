<script setup lang="ts">
import logo from '@app/shared/assets/logo.svg'
import brand from '@app/shared/data/app.json'
import VideoPlayer from '../components/VideoPlayer.vue'
import { Bridge } from '../bridge'
import { useChat } from '../stores/chat'
import { ref } from 'vue'
import ThemeSwitch from '@app/shared/src/components/ThemeSwitch.vue'
const chat = useChat()
const playing = ref(false)
const confirmLogout = ref(false)
function revoke() {
  confirmLogout.value = true
}
</script>
<template>
  <div class="workspace">
    <aside>
      <div class="brand"><img :src="logo" alt="" />{{ brand.name }}</div>
      <nav>
        <v-btn to="/room" exact prepend-icon="mdi-forum-outline" variant="text">Chat</v-btn>
        <v-btn to="/saved" prepend-icon="mdi-bookmark-outline" variant="text">
          Saved · {{ chat.view?.Saved?.length || 0 }}
        </v-btn>
      </nav>
      <footer>
        <span id="username">{{ chat.name }}</span>
        <ThemeSwitch />
        <v-btn icon="mdi-devices" variant="text" :disabled="chat.busy" title="Sign out on all devices"
          aria-label="Sign out on all devices" @click="revoke" />
        <v-btn
          id="logout"
          variant="text"
          icon="mdi-logout"
          aria-label="Sign out"
          :disabled="chat.busy"
          @click="chat.run(() => Bridge.Logout(false))"
        />
      </footer>
    </aside>
    <div class="content">
      <header>
        <h1>{{ $route.name === 'saved' ? 'Saved' : 'Public chat' }}</h1>
        <v-btn icon="mdi-play-box-outline" variant="text" aria-label="Video player" title="Video player"
        :aria-pressed="playing" @click="playing = !playing" />
        <v-btn
          icon="mdi-refresh"
          variant="text"
          title="Refresh"
          aria-label="Refresh"
          :disabled="chat.busy"
          @click="chat.run(Bridge.Refresh)"
        />
      </header>
      <VideoPlayer v-if="playing" @close="playing = false" />
      <div v-if="chat.error" id="error" role="alert">{{ chat.error }}</div>
      <div v-if="chat.view?.Notice" class="bookmark-notice" role="status">
        <v-icon icon="mdi-information-outline" size="20" />
        <span>{{ chat.view.Notice }}</span>
        <v-btn variant="text" size="small" :disabled="chat.busy" @click="chat.run(Bridge.Refresh)">
          Refresh list
        </v-btn>
      </div>
      <router-view />
    </div>
  </div>
  <v-dialog v-model="confirmLogout" max-width="420">
    <v-card title="Sign out on all devices?" text="Each device will require the password the next time you sign in.">
      <v-card-actions>
        <v-btn @click="confirmLogout = false">Cancel</v-btn>
        <v-btn color="error" @click="confirmLogout = false; chat.run(() => Bridge.Logout(true))">Revoke access</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
