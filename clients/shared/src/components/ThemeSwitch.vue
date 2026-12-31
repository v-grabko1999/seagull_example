<script setup lang="ts">
import { useThemeSwitch } from '../composables/useThemeSwitch'
const { label, icon, toggle } = useThemeSwitch()
</script>

<template>
  <v-btn :icon="icon" :aria-label="label" :title="label" @click="toggle" />
</template>
