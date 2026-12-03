/** First-run state comes from the server. Browser drafts cannot complete setup. */
import { computed, reactive } from 'vue'
import { onboardingApi } from '@/api/endpoints'
import type { OnboardingState, TestModelResult } from '@/api/types'

const state = reactive({
  completed: false,
  steps: { model: false, persona: false, wechat: false } as Required<OnboardingState['steps']>,
  source: 'unavailable' as 'api' | 'unavailable',
  ready: false,
  loading: false,
  error: '',
})
let bootstrapTask: Promise<void> | null = null

function applyRemote(ob: OnboardingState): void {
  state.completed = ob.completed
  state.steps = { model: ob.steps?.model ?? false, persona: ob.steps?.persona ?? false, wechat: ob.steps?.wechat ?? false }
}

async function bootstrap(): Promise<void> {
  if (state.ready) return
  if (bootstrapTask) return bootstrapTask
  bootstrapTask = (async () => {
    state.loading = true
    state.error = ''
    try {
      applyRemote(await onboardingApi.get())
      state.source = 'api'
      state.ready = true
    } catch (e) {
      state.source = 'unavailable'
      state.ready = false
      state.error = e instanceof Error ? e.message : '引导状态读取失败'
    } finally {
      state.loading = false
      bootstrapTask = null
    }
  })()
  return bootstrapTask
}

/** Step progress is transient UI feedback; completion still needs server commit. */
function markStep(step: keyof OnboardingState['steps'], done = true): void {
  state.steps = { ...state.steps, [step]: done }
}
async function testModel(input: { baseUrl: string; apiKey: string; model: string }): Promise<TestModelResult> {
  try { return await onboardingApi.testModel(input) }
  catch (e) { return { ok: false, error: e instanceof Error ? e.message : '模型连接测试失败' } }
}
async function complete(): Promise<void> {
  state.loading = true
  state.error = ''
  try {
    await onboardingApi.complete()
    state.completed = true
    state.source = 'api'
    state.ready = true
  } catch (e) {
    state.error = e instanceof Error ? e.message : '引导完成状态未保存'
    throw e
  } finally { state.loading = false }
}
async function reset(): Promise<void> {
  state.loading = true
  state.error = ''
  try {
    await onboardingApi.reset()
    state.completed = false
    state.ready = false
  } catch (e) {
    state.error = e instanceof Error ? e.message : '引导重置未保存'
    throw e
  } finally { state.loading = false }
}
export function useOnboardingStore() {
  return { state, completed: computed(() => state.completed), bootstrap, markStep, testModel, complete, reset }
}
