import '@mdi/font/css/materialdesignicons.css'
import 'vuetify/styles'
import { createVuetify } from 'vuetify'
import { aliases, mdi } from 'vuetify/iconsets/mdi'

export const vuetify = createVuetify({
  theme: {
    defaultTheme: 'light',
    themes: {
      light: { dark: false, colors: { primary: '#074d60', background: '#f5f8f8' } },
      dark: { dark: true, colors: { primary: '#93dfdc', background: '#0b1d25' } },
    },
  },
  icons: { defaultSet: 'mdi', aliases, sets: { mdi } },
})
