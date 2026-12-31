import { computed } from 'vue'
import { usePreferences } from '../stores/preferences'

export function useThemeSwitch() {
  const prefs = usePreferences()
  const label = computed(() => (prefs.dark ? 'Light theme' : 'Dark theme'))
  const icon = computed(() => (prefs.dark ? 'mdi-weather-sunny' : 'mdi-weather-night'))
  return {
    label,
    icon,
    toggle: () => {
      prefs.dark = !prefs.dark
    },
  }
}
