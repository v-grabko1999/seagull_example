import { defineStore } from 'pinia'
import { computed, onScopeDispose, ref, shallowRef } from 'vue'
import { Bridge, watchWindow, type Workspace } from '../bridge'

export const useChat = defineStore('chat', () => {
  const view = shallowRef<Workspace>()
  const name = computed(() => view.value?.Name || '')
  const busy = ref(false)
  const error = ref('')

  function display(next: Workspace) {
    if (!view.value || next.Revision > view.value.Revision) view.value = next
  }
  onScopeDispose(watchWindow(display))
  Bridge.Restore()
    .then(display)
    .catch((e) => {
      error.value = String(e)
    })

  async function run(action: () => Promise<void>) {
    if (busy.value) return false
    error.value = ''
    busy.value = true
    try {
      await action()
      return true
    } catch (e) {
      error.value = e instanceof Error ? e.message : String(e)
      return false
    } finally {
      busy.value = false
    }
  }
  return { view, name, error, busy, run }
})
