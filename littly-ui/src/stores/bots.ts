/**
 * 单实例角色信息。旧页面仍用 botId 参数，统一固定为 owner。
 * 身份由正式 /littly/api/instance 返回，不从聊天推断，也不从浏览器历史选择。
 */
import { computed, reactive } from 'vue'
import { request } from '@/api/client'
import type { Bot } from '@/api/types'

const state = reactive({
  bots: [] as Bot[],
  currentBotId: null as string | null,
  ready: false,
  loading: false,
  error: '',
})

let bootstrapTask: Promise<void> | null = null

// The remaining pages still accept a bot id, but this product has exactly one
// persona. Stale localStorage or an inferred channel id cannot select another.
function setCurrent(id: string): void {
  if (id === 'owner' && state.bots.some((b) => b.id === id)) state.currentBotId = id
}

/** 取不到列表时也不抛错：页面用 currentBotId 可能为 null 自行处理空态。 */
async function bootstrap(): Promise<void> {
  if (state.ready) return
  if (bootstrapTask) return bootstrapTask
  bootstrapTask = (async () => {
    state.loading = true
    state.error = ''
    try {
      const instance = await request<{ mode: string; person: Bot }>('/littly/api/instance')
      if (instance.mode !== 'single-person' || instance.person?.id !== 'owner') {
        throw new Error('实例角色信息格式异常')
      }
      state.bots = [instance.person]
      state.currentBotId = instance.person.id
      state.ready = true
    } catch (e) {
      state.error = e instanceof Error ? e.message : '加载实例角色失败'
    } finally {
      state.loading = false
      bootstrapTask = null
    }
  })()
  return bootstrapTask
}

/**
 * 兼容旧聊天响应中的 owner 身份；其他 id 不会成为当前实例角色。
 */
function adopt(id: string, name = '她'): void {
  if (id !== 'owner') return
  if (!state.bots.some((b) => b.id === id)) state.bots = [{ id, name }]
  setCurrent(id)
  state.ready = true
}

/**
 * 修改角色后强制刷新实例投影。
 */
async function refresh(): Promise<void> {
  state.ready = false
  bootstrapTask = null
  await bootstrap()
}

/** 换账号后重置（页面/守卫不需要主动调，AppShell 登出时调）。 */
function reset(): void {
  state.bots = []
  state.currentBotId = null
  state.ready = false
  state.error = ''
}

export function useBots() {
  const currentBotId = computed(() => state.currentBotId)
  const currentBot = computed(() => state.bots.find((b) => b.id === state.currentBotId) ?? null)
  return {
    state,
    bots: computed(() => state.bots),
    currentBotId,
    currentBot,
    bootstrap,
    refresh,
    adopt,
    setCurrent,
    reset,
  }
}
