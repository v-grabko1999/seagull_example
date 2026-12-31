import { createRouter, createWebHashHistory } from 'vue-router'
import { useChat } from '../stores/chat'
import AuthPage from '../pages/AuthPage.vue'
import ChatPage from '../pages/ChatPage.vue'

export const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/', name: 'login', component: AuthPage },
    { path: '/register', name: 'register', component: AuthPage },
    { path: '/room', name: 'room', component: ChatPage },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach((to) => {
  const signedIn = !!useChat().name
  if (!signedIn && to.name === 'room') return '/'
  if (signedIn && to.name !== 'room') return '/room'
})
