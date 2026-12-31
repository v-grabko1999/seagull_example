<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useChat } from '../stores/chat'
import CoastArt from '../components/CoastArt.vue'
import ThemeSwitch from '@app/shared/src/components/ThemeSwitch.vue'
import { useNetwork } from '../composables/useNetwork'

const route = useRoute()
const register = computed(() => route.name === 'register')
const chat = useChat()
const offline = useNetwork()
const login = ref('')
const password = ref('')
const show = ref(false)
watch(register, () => {
  password.value = ''
  show.value = false
  chat.error = ''
})
function submit() {
  return chat.login({ Login: login.value.trim(), Password: password.value }, register.value)
}
</script>

<template>
  <div class="landing">
    <div class="island">
      <CoastArt />
      <form class="auth" @submit.prevent="submit">
        <div class="form-title">
          <h1>{{ register ? 'Sign up' : 'Sign in to chat' }}</h1>
          <ThemeSwitch />
        </div>
        <p>{{ register ? 'Choose a name for the public room.' : 'Welcome to Seagull.' }}</p>
        <v-text-field
          v-model="login"
          label="Name"
          name="login"
          autocomplete="username"
          variant="outlined"
          hide-details
          required
          maxlength="24"
        />
        <v-text-field
          v-model="password"
          label="Password"
          name="password"
          :autocomplete="register ? 'new-password' : 'current-password'"
          :type="show ? 'text' : 'password'"
          :append-inner-icon="show ? 'mdi-eye-off-outline' : 'mdi-eye-outline'"
          @click:append-inner="show = !show"
          variant="outlined"
          hide-details
          required
        />
        <small v-if="register">Use at least 8 characters</small>
        <div v-if="offline || chat.error" role="alert">
          {{ chat.error || 'You are offline. Connect to the network to sign in.' }}
        </div>
        <v-btn type="submit" :loading="chat.busy" :disabled="offline" color="primary" size="large" flat>
          {{ register ? 'Create account' : 'Sign in' }}
        </v-btn>
        <router-link :to="register ? '/' : '/register'">{{
          register ? 'Already have an account? Sign in' : 'Create account'
        }}</router-link>
      </form>
    </div>
  </div>
</template>
