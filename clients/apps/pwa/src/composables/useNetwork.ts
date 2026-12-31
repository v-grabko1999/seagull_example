import { onMounted, onUnmounted, ref } from 'vue'

export function useNetwork() {
  const offline = ref(!navigator.onLine)
  const update = () => {
    offline.value = !navigator.onLine
  }
  onMounted(() => {
    window.addEventListener('offline', update)
    window.addEventListener('online', update)
  })
  onUnmounted(() => {
    window.removeEventListener('offline', update)
    window.removeEventListener('online', update)
  })
  return offline
}
