import { createRouter, createWebHashHistory } from 'vue-router'
import { useChat } from '../stores/chat'
import DefaultLayout from '../layouts/DefaultLayout.vue'
import AuthPage from '../pages/AuthPage.vue'
import ChatPage from '../pages/ChatPage.vue'
import SavedPage from '../pages/SavedPage.vue'

export const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/', name: 'login', component: AuthPage },
    { path: '/register', name: 'register', component: AuthPage },
    {
      path: '/room',
      component: DefaultLayout,
      meta: { requiresLogin: true },
      children: [
        { path: '', name: 'room', component: ChatPage },
        { path: '/saved', name: 'saved', component: SavedPage },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach((to) => {
  if (to.meta.requiresLogin && !useChat().name) return '/'
  if (!to.meta.requiresLogin && useChat().name) return '/room'
})
