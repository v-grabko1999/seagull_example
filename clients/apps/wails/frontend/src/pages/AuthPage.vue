<script setup lang="ts">
import logo from '@app/shared/assets/logo.svg'
import brand from '@app/shared/data/app.json'
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { Bridge } from '../bridge'
import ThemeSwitch from '@app/shared/src/components/ThemeSwitch.vue'
import { useChat } from '../stores/chat'

const chat = useChat()
const route = useRoute()
const register = computed(() => route.name === 'register')
const login = ref('')
const password = ref('')
watch(register, () => {
  password.value = ''
  chat.error = ''
})
function submit() {
  return chat.run(() => Bridge.Enter(login.value, password.value, register.value))
}
</script>
<template>
  <div class="landing">
    <v-card class="auth-box" rounded="xl" flat>
      <div class="brand"><img :src="logo" alt="" />{{ brand.name }} <v-spacer /><ThemeSwitch /></div>
      <div class="tabs">
        <v-btn id="signin" to="/" variant="text" exact>Sign in</v-btn>
        <v-btn id="signup" to="/register" variant="text">Sign up</v-btn>
      </div>
      <form id="auth" @submit.prevent="submit">
        <v-text-field
          id="login"
          label="Name"
          v-model="login"
          variant="outlined"
          autocomplete="username"
          required
          maxlength="24"
          hide-details
        />
        <v-text-field
          id="password"
          v-model="password"
          label="Password"
          type="password"
          variant="outlined"
          :autocomplete="register ? 'new-password' : 'current-password'"
          :hint="register ? 'At least 8 characters' : ''"
          :persistent-hint="register"
          required
        />
        <div id="error" v-if="chat.error || chat.view?.Notice" role="alert">
          {{ chat.error || chat.view?.Notice }}
        </div>
        <v-btn id="submit" color="primary" flat size="large" :loading="chat.busy" type="submit">
          {{ register ? 'Create account' : 'Sign in' }}
        </v-btn>
      </form>
    </v-card>
  </div>
</template>
