import { createRouter, createWebHistory } from 'vue-router'
import LivingShell from '@/layouts/LivingShell.vue'
import ObservatoryShell from '@/layouts/ObservatoryShell.vue'
import { api } from '@/api/client'

let setupChecked = false
let needsOnboarding = false

export function markSetupCompleted() {
  setupChecked = true
  needsOnboarding = false
}

export const router = createRouter({
  history: createWebHistory(),
  scrollBehavior() {
    return { top: 0 }
  },
  routes: [
    {
      path: '/setup',
      name: 'setup',
      component: () => import('@/pages/OnboardingPage.vue'),
      meta: { title: '初始化 · Littly' },
    },
    {
      path: '/',
      name: 'landing',
      component: () => import('@/pages/LandingPage.vue'),
      meta: { title: 'Littly' },
    },
    { path: '/living', redirect: '/space' },
    { path: '/talk', redirect: '/space/talk' },
    { path: '/chronicle', redirect: '/space/chronicle' },
    { path: '/self', redirect: '/space/self' },
    {
      path: '/space',
      component: LivingShell,
      children: [
        {
          path: '',
          name: 'living',
          component: () => import('@/pages/LivingPage.vue'),
          meta: { title: '此刻 · Littly' },
        },
        {
          path: 'talk',
          name: 'talk',
          component: () => import('@/pages/TalkPage.vue'),
          meta: { title: '交谈 · Littly' },
        },
        {
          path: 'chronicle',
          name: 'chronicle',
          component: () => import('@/pages/ChroniclePage.vue'),
          meta: { title: '记叙与人 · Littly' },
        },
        {
          path: 'self',
          name: 'self',
          component: () => import('@/pages/SelfPage.vue'),
          meta: { title: '她自己 · Littly' },
        },
        {
          path: 'settings',
          name: 'settings',
          component: () => import('@/pages/SettingsPage.vue'),
          meta: { title: '设置 · Littly' },
        },
      ],
    },
    {
      path: '/observatory',
      component: ObservatoryShell,
      children: [
        {
          path: '',
          name: 'obs-overview',
          component: () => import('@/pages/observatory/OverviewPage.vue'),
          meta: { title: '运行概览 · 观测台' },
        },
        {
          path: 'traces',
          name: 'obs-traces',
          component: () => import('@/pages/observatory/TracesPage.vue'),
          meta: { title: '推理回放 · 观测台' },
        },
        {
          path: 'acp',
          name: 'obs-acp',
          component: () => import('@/pages/observatory/AcpPage.vue'),
          meta: { title: 'ACP 契约 · 观测台' },
        },
        {
          path: 'boundary',
          name: 'obs-boundary',
          component: () => import('@/pages/observatory/BoundaryPage.vue'),
          meta: { title: '边界与审计 · 观测台' },
        },
        {
          path: 'intake',
          name: 'obs-intake',
          component: () => import('@/pages/observatory/IntakePage.vue'),
          meta: { title: '知识与工作台 · 观测台' },
        },
      ],
    },
  ],
})

router.beforeEach(async (to) => {
  if (to.path === '/' || to.path === '/setup' || to.path.startsWith('/observatory')) return true
  if (!setupChecked) {
    setupChecked = true
    try {
      const st = await api.setupStatus()
      needsOnboarding = !st.initialized
    } catch {
      needsOnboarding = false
    }
  }
  if (needsOnboarding) {
    return { path: '/setup' }
  }
  return true
})

router.afterEach((to) => {
  if (typeof to.meta?.title === 'string') {
    document.title = to.meta.title
  }
})
