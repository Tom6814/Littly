<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  ArrowLeft,
  ArrowRight,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Circle,
  Eye,
  EyeOff,
  Loader2,
  RefreshCw,
  ShieldCheck,
  Sparkles,
  XCircle,
} from 'lucide-vue-next'
import CardSettingsEditor from '@/components/CardSettingsEditor.vue'
import { api } from '@/api/client'
import type { IdentityProfile, IdentitySeed, ProviderDescriptor, SetupStatus, SetupTestReport } from '@/api/types'
import { markSetupCompleted } from '@/router'
import { saveOwnerToken } from '@/composables/useSession'

const router = useRouter()

type Step = 'welcome' | 'model' | 'verify' | 'profile' | 'identity' | 'review' | 'ready'
const step = ref<Step>('welcome')

const loading = ref(true)
const backendUnavailable = ref(false)
const status = ref<SetupStatus | null>(null)
const errorMsg = ref('')
const noticeMsg = ref('')
const issuedOwnerToken = ref('')

// Main model form state (non-sensitive fields only; API key is never stored in browser storage)
const format = ref('openai')
const baseUrl = ref('')
const modelId = ref('')
const apiKeyInput = ref('')
const showApiKey = ref(false)
const clearSavedKey = ref(false)

// Advanced model options (collapsed by default)
const showAdvanced = ref(false)
const thinking = ref('enabled')
const reasoningEffort = ref('high')
const streamMode = ref('auto')
const timeoutSeconds = ref(90)

// Optional Growth model role
const enableGrowthModel = ref(false)
const growthFormat = ref('openai')
const growthBaseUrl = ref('')
const growthModelId = ref('')
const growthApiKey = ref('')

// Verification state
const saving = ref(false)
const testing = ref(false)
const completing = ref(false)
const verifyTools = ref(false)
const testReport = ref<SetupTestReport | null>(null)

// Structured stable facts are small, explicit product inputs. They stay
// independent from the freeform identity conception and evolving SELF.
const profileName = ref('Littly')
const profileNickname = ref('')
const profileBirthDate = ref('')
const profileBirthDateInput = ref<HTMLInputElement | null>(null)
const profileBirthDateBadInput = ref(false)
const savingProfile = ref(false)
const cardEditor = ref<{ saveContacts: () => Promise<boolean> } | null>(null)

// Optional first-run identity seed. The raw description stays transient in the
// page; only the reviewed structured seed is submitted for persistence.
const identityRaw = ref('')
const seedDraft = ref<IdentitySeed | null>(null)
const parsingIdentity = ref(false)
const confirmingSeed = ref(false)

const IDENTITY_RAW_DRAFT_KEY = 'littly_onboarding_identity_raw'
const IDENTITY_SEED_DRAFT_KEY = 'littly_onboarding_identity_seed'
const ONBOARDING_STEP_DRAFT_KEY = 'littly_onboarding_step'

function sessionGet(key: string): string {
  try {
    return sessionStorage.getItem(key) || ''
  } catch {
    return ''
  }
}

function sessionSet(key: string, value: string) {
  try {
    if (value) sessionStorage.setItem(key, value)
    else sessionStorage.removeItem(key)
  } catch {
    // ignore storage failures; the wizard still works in-memory
  }
}

try {
  identityRaw.value = sessionGet(IDENTITY_RAW_DRAFT_KEY)
  const savedSeed = sessionGet(IDENTITY_SEED_DRAFT_KEY)
  if (savedSeed) seedDraft.value = JSON.parse(savedSeed) as IdentitySeed
  const savedStep = sessionGet(ONBOARDING_STEP_DRAFT_KEY) as Step
  if (['model', 'verify', 'profile', 'identity', 'review'].includes(savedStep) && (savedStep !== 'review' || seedDraft.value)) {
    step.value = savedStep
  }
} catch {
  // A corrupted draft must never block first-run setup.
}

watch(identityRaw, (value) => sessionSet(IDENTITY_RAW_DRAFT_KEY, value))
watch(seedDraft, (value) => sessionSet(IDENTITY_SEED_DRAFT_KEY, value ? JSON.stringify(value) : ''), { deep: true })
watch(step, (value) => sessionSet(ONBOARDING_STEP_DRAFT_KEY, value === 'welcome' || value === 'ready' ? '' : value))

function clearOnboardingDrafts() {
  sessionSet(IDENTITY_RAW_DRAFT_KEY, '')
  sessionSet(IDENTITY_SEED_DRAFT_KEY, '')
  sessionSet(ONBOARDING_STEP_DRAFT_KEY, '')
}

function editModelConfig() {
  errorMsg.value = ''
  noticeMsg.value = ''
  step.value = 'model'
}

const providers = computed<ProviderDescriptor[]>(() => status.value?.providers || [])
const selectedProvider = computed(() =>
  providers.value.find((p) => p.format === format.value) || providers.value[0] || null,
)

const stepList: Array<{ id: Step; label: string }> = [
  { id: 'welcome', label: '初见' },
  { id: 'model', label: '模型连接' },
  { id: 'verify', label: '连接检查' },
  { id: 'profile', label: '基本身份' },
  { id: 'identity', label: '身份设想' },
  { id: 'review', label: '确认身份' },
  { id: 'ready', label: '进入空间' },
]

type SeedSectionKey =
  | 'identity'
  | 'background'
  | 'personality_tendencies'
  | 'interests'
  | 'expression_style'
  | 'relationship_starting_point'
  | 'values_and_boundaries'

const seedSectionMeta: Array<{ key: SeedSectionKey; title: string }> = [
  { key: 'identity', title: '最初的身份' },
  { key: 'background', title: '背景与起点' },
  { key: 'personality_tendencies', title: '性格倾向' },
  { key: 'interests', title: '兴趣与偏好' },
  { key: 'expression_style', title: '表达风格' },
  { key: 'relationship_starting_point', title: '关系起点' },
  { key: 'values_and_boundaries', title: '价值观与边界' },
]

const seedSections = computed(() => {
  if (!seedDraft.value) return []
  return seedSectionMeta.map((section) => ({
    ...section,
    items: seedDraft.value?.[section.key] || [],
  }))
})

function applyStatus(st: SetupStatus) {
  status.value = st
  format.value = st.main_model?.format || 'openai'
  baseUrl.value = st.main_model?.base_url || ''
  modelId.value = st.main_model?.model || 'deepseek-flash'
  thinking.value = st.main_model?.thinking || 'enabled'
  reasoningEffort.value = st.main_model?.reasoning_effort || 'high'
  streamMode.value = st.main_model?.stream || 'auto'
  timeoutSeconds.value = st.main_model?.timeout_seconds || 90
  testReport.value = st.last_test || null
  if (st.growth_model?.model) {
    enableGrowthModel.value = true
    growthFormat.value = st.growth_model.format || format.value
    growthBaseUrl.value = st.growth_model.base_url || ''
    growthModelId.value = st.growth_model.model
  }
}

async function loadStatus() {
  loading.value = true
  backendUnavailable.value = false
  errorMsg.value = ''
  try {
    const st = await api.setupStatus()
    applyStatus(st)
    try {
      const profile = await api.getIdentityProfile()
      profileName.value = profile.name || 'Littly'
      profileNickname.value = profile.nickname || ''
      profileBirthDate.value = profile.birth_date || ''
    } catch {
      // The runtime supplies a compatible Littly default even before the first
      // profile row exists; profile loading must not block model recovery.
    }
    const requestedStep = router.currentRoute.value.query.step
    if (requestedStep === 'profile' && st.can_complete) {
      step.value = 'profile'
    } else if (st.state === 'in_progress' && step.value === 'welcome') {
      // If partially configured, resume smoothly at model/verify.
      step.value = st.last_test ? 'verify' : 'model'
    }
  } catch (e) {
    backendUnavailable.value = true
    errorMsg.value = e instanceof Error ? e.message : '暂时无法连接到本地服务'
  } finally {
    loading.value = false
  }
}

function selectProvider(p: ProviderDescriptor) {
  format.value = p.format
  baseUrl.value = p.default_base_url || ''
  if (!modelId.value || providers.value.some((x) => x.default_model === modelId.value)) {
    modelId.value = p.default_model
  }
  clearSavedKey.value = false
}

const keyValidationHint = computed(() => {
  if (!selectedProvider.value?.requires_api_key) return ''
  if (apiKeyInput.value.trim()) {
    if (apiKeyInput.value.trim().length < 8) return '密钥长度看起来过短，请核对是否复制完整。'
    return ''
  }
  if (status.value?.main_model?.has_api_key && !clearSavedKey.value) return ''
  return '当前尚未配置 API Key，请填写后保存并验证。'
})

async function saveAndContinueToVerify() {
  errorMsg.value = ''
  noticeMsg.value = ''
  if (!modelId.value.trim()) {
    errorMsg.value = '请填写模型名称'
    return
  }
  saving.value = true
  try {
    const st = await api.saveSetupConfig({
      main_model: {
        format: format.value,
        base_url: baseUrl.value.trim(),
        model: modelId.value.trim(),
        api_key: apiKeyInput.value.trim() || undefined,
        clear_api_key: clearSavedKey.value,
        thinking: thinking.value,
        reasoning_effort: reasoningEffort.value,
        stream: streamMode.value,
        timeout_seconds: timeoutSeconds.value,
      },
      growth_model: {
        enabled: enableGrowthModel.value,
        format: growthFormat.value,
        base_url: growthBaseUrl.value.trim(),
        model: growthModelId.value.trim(),
        api_key: growthApiKey.value.trim() || undefined,
      },
    })
    apiKeyInput.value = ''
    growthApiKey.value = ''
    clearSavedKey.value = false
    applyStatus(st)
    noticeMsg.value = '模型配置已保存。'
    step.value = 'verify'
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '保存配置失败'
  } finally {
    saving.value = false
  }
}

async function runConnectionTest() {
  if (testing.value) return
  testing.value = true
  errorMsg.value = ''
  noticeMsg.value = ''
  try {
    const rep = await api.testSetupConnection(verifyTools.value)
    testReport.value = rep
    const st = await api.setupStatus()
    applyStatus(st)
    if (rep.ok) {
      noticeMsg.value = rep.summary
    } else {
      errorMsg.value = rep.summary
    }
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '连接验证请求失败'
  } finally {
    testing.value = false
  }
}

async function finishOnboarding() {
  if (completing.value) return
  completing.value = true
  errorMsg.value = ''
  try {
    const st = await api.completeSetup()
    applyStatus(st)
    if (st.owner_token) {
      issuedOwnerToken.value = st.owner_token
      saveOwnerToken(st.owner_token)
    }
    markSetupCompleted()
    clearOnboardingDrafts()
    step.value = 'ready'
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '初始化完成检查未通过'
  } finally {
    completing.value = false
  }
}

function canOpenStep(target: Step): boolean {
  if (target === 'ready') return Boolean(status.value?.initialized)
  if (target === 'profile') return Boolean(status.value?.can_complete)
  if (target === 'identity') return Boolean(status.value?.can_complete)
  if (target === 'review') return Boolean(status.value?.can_complete && seedDraft.value)
  return true
}

function continueToProfile() {
  if (!status.value?.can_complete) {
    errorMsg.value = '请先完成连接验证。'
    return
  }
  errorMsg.value = ''
  step.value = 'profile'
}

function validCalendarDate(value: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return false
  const date = new Date(`${value}T00:00:00Z`)
  return !Number.isNaN(date.getTime()) && date.toISOString().slice(0, 10) === value
}

function syncBirthDateValidity() {
  profileBirthDateBadInput.value = Boolean(profileBirthDateInput.value?.validity.badInput)
}

function queueBirthDateValiditySync() {
  window.setTimeout(syncBirthDateValidity, 0)
}

const profileBirthDateHint = computed(() => {
  if (profileBirthDateBadInput.value) {
    return '生日填写不完整或不是真实存在的日期；请改正，或清空后留空。'
  }
  const value = profileBirthDate.value.trim()
  if (!value) return ''
  if (validCalendarDate(value)) return ''
  return '生日必须留空，或填写完整且真实存在的 YYYY-MM-DD 日期。'
})

async function saveProfileAndContinue() {
  if (savingProfile.value) return
  errorMsg.value = ''
  noticeMsg.value = ''
  if (!profileName.value.trim()) {
    errorMsg.value = '名字不能为空；如果暂时没有想法，可以保留 Littly。'
    return
  }
  if (profileBirthDateHint.value) {
    errorMsg.value = profileBirthDateHint.value
    return
  }
  savingProfile.value = true
  try {
    if (cardEditor.value && !(await cardEditor.value.saveContacts())) {
      return
    }
    const saved: IdentityProfile = await api.saveIdentityProfile({
      name: profileName.value.trim(),
      nickname: profileNickname.value.trim() || undefined,
      birth_date: profileBirthDate.value.trim() || undefined,
    })
    profileName.value = saved.name
    profileNickname.value = saved.nickname || ''
    profileBirthDate.value = saved.birth_date || ''
    noticeMsg.value = '基本身份已保存。'
    step.value = 'identity'
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '保存基本身份失败'
  } finally {
    savingProfile.value = false
  }
}

async function parseIdentityDescription() {
  if (parsingIdentity.value) return
  errorMsg.value = ''
  noticeMsg.value = ''
  if (!identityRaw.value.trim()) {
    errorMsg.value = '先写一点内容，或直接跳过。'
    return
  }
  parsingIdentity.value = true
  try {
    const seed = await api.parseIdentitySeed(identityRaw.value.trim())
    seedDraft.value = seed
    step.value = 'review'
    noticeMsg.value = '已整理好，请检查。'
  } catch (e) {
    const raw = e instanceof Error ? e.message : ''
    errorMsg.value = raw.includes('identity seed compiler output is not strict JSON')
      ? '这次没有整理成功。可以重试，或先跳过。'
      : raw || '身份描述整理失败'
  } finally {
    parsingIdentity.value = false
  }
}

function removeSeedItem(sectionKey: SeedSectionKey, index: number) {
  seedDraft.value?.[sectionKey]?.splice(index, 1)
}

function confirmedSeedPayload(): IdentitySeed {
  const clone = JSON.parse(JSON.stringify(seedDraft.value)) as IdentitySeed
  for (const section of seedSectionMeta) {
    clone[section.key] = (clone[section.key] || []).filter((item) => item.source !== 'inferred' || item.confirmed)
  }
  clone.version = 1
  return clone
}

async function confirmIdentitySeed() {
  if (confirmingSeed.value || !seedDraft.value) return
  confirmingSeed.value = true
  errorMsg.value = ''
  noticeMsg.value = ''
  try {
    await api.confirmIdentitySeed(confirmedSeedPayload())
    noticeMsg.value = '初始身份已保存。'
    await finishOnboarding()
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '保存初始身份失败'
  } finally {
    confirmingSeed.value = false
  }
}

async function skipIdentitySeed() {
  seedDraft.value = null
  await finishOnboarding()
}

function enterSpace(target: '/' | '/space' | '/space/talk') {
  markSetupCompleted()
  router.push(target)
}

onMounted(loadStatus)
</script>

<template>
  <div class="setup-page">
    <div class="setup-container">
      <!-- Top bar -->
      <header class="setup-topbar">
        <div class="setup-brand">
          <span class="setup-mark" aria-hidden="true">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none">
              <circle cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2" opacity="0.35" />
              <circle cx="12" cy="12" r="4.5" fill="currentColor" />
            </svg>
          </span>
          <span class="setup-brand-name">Littly</span>
        </div>

        <nav class="step-pills" aria-label="初始化步骤">
          <button
            v-for="(s, idx) in stepList"
            :key="s.id"
            type="button"
            class="step-pill"
            :class="{ 'is-active': step === s.id }"
            :disabled="!canOpenStep(s.id)"
            @click="canOpenStep(s.id) ? (step = s.id) : null"
          >
            <span class="step-idx">{{ idx + 1 }}</span>
            <span>{{ s.label }}</span>
          </button>
        </nav>

        <RouterLink v-if="status?.initialized" to="/space" class="btn-secondary">
          返回生活空间
        </RouterLink>
      </header>

      <div v-if="backendUnavailable" class="m3-card error-card">
        <h2>服务还没有启动</h2>
        <p class="prose">{{ errorMsg }}</p>
        <p class="meta-line">
          请先启动本地 Littly 服务，然后重新检测。
        </p>
        <button type="button" class="btn-primary" @click="loadStatus">
          <RefreshCw :size="15" />
          重新检测
        </button>
      </div>

      <div v-else-if="loading" class="m3-card-tonal">
        <p class="meta-line">正在准备…</p>
      </div>

      <template v-else>
        <div v-if="errorMsg" class="error-banner">{{ errorMsg }}</div>
        <div v-if="noticeMsg" class="notice-banner">{{ noticeMsg }}</div>

        <!-- Step 1: Welcome -->
        <section v-if="step === 'welcome'" class="m3-card-hero welcome-hero">
          <div class="welcome-grid">
            <div>
              <h1>为 Littly 准备好她的生活空间</h1>
              <p class="page-subtitle">
                在开始之前，先连接语言模型，再为她准备一个自然的起点。
              </p>

              <div class="welcome-steps">
                <div class="m3-card-tonal mini-step">
                  <h3>1. 连接语言模型</h3>
                  <p class="meta-line">选择模型并填入凭证。</p>
                </div>
                <div class="m3-card-tonal mini-step">
                  <h3>2. 真实连接验证</h3>
                  <p class="meta-line">确认她能正常回应。</p>
                </div>
                <div class="m3-card-tonal mini-step">
                  <h3>3. 进入生活空间</h3>
                  <p class="meta-line">写下或跳过她的初始身份设想。</p>
                </div>
              </div>

              <div class="action-row">
                <button type="button" class="btn-primary" @click="step = 'model'">
                  <span>开始配置</span>
                  <ArrowRight :size="16" />
                </button>
                <RouterLink v-if="status?.initialized" to="/space" class="btn-secondary">
                  直接进入生活空间
                </RouterLink>
              </div>
            </div>

            <div class="welcome-artwork" aria-hidden="true">
              <svg viewBox="0 0 220 220" fill="none" class="aura-svg">
                <circle cx="110" cy="110" r="96" stroke="currentColor" stroke-opacity="0.12" stroke-width="1.5" />
                <circle cx="110" cy="110" r="68" stroke="currentColor" stroke-opacity="0.22" stroke-width="1.5" />
                <circle cx="110" cy="110" r="40" fill="currentColor" fill-opacity="0.14" />
                <circle cx="110" cy="110" r="16" fill="currentColor" />
              </svg>
            </div>
          </div>
        </section>

        <!-- Step 2: Model Configuration -->
        <section v-if="step === 'model'" class="setup-stack">
          <div class="m3-card">
            <div class="card-header">
              <div>
                <h2>选择模型</h2>
              </div>
            </div>

            <div class="provider-grid">
              <button
                v-for="p in providers"
                :key="p.format"
                type="button"
                class="provider-card"
                :class="{ 'is-selected': format === p.format }"
                @click="selectProvider(p)"
              >
                <div class="provider-top">
                  <h3>{{ p.label }}</h3>
                  <span class="meta-muted">{{ p.format }}</span>
                </div>
                <p class="meta-line">{{ p.description }}</p>
              </button>
            </div>
          </div>

          <div class="m3-card">
            <div class="card-header">
              <div>
                <h2>主语言模型配置</h2>
                <p class="meta-line">密钥只保存在这台机器上。</p>
              </div>
              <ShieldCheck :size="20" class="shield-icon" />
            </div>

            <div class="form-grid">
              <label class="field-group">
                <span class="field-label">模型名称</span>
                <input
                  v-model="modelId"
                  type="text"
                  class="field-input"
                  :placeholder="selectedProvider?.default_model || 'deepseek-flash'"
                />
              </label>

              <label v-if="selectedProvider?.format !== 'local'" class="field-group">
                <span class="field-label">接口地址</span>
                <input
                  v-model="baseUrl"
                  type="url"
                  class="field-input"
                  :placeholder="selectedProvider?.default_base_url || 'https://api.deepseek.com'"
                />
              </label>

              <div v-if="selectedProvider?.requires_api_key" class="field-group field-full">
                <span class="field-label">API Key</span>
                <div v-if="status?.main_model?.has_api_key && !clearSavedKey" class="saved-key-bar">
                  <span class="meta-line">
                    已保存密钥：<strong>{{ status.main_model.api_key_masked }}</strong>
                  </span>
                  <button type="button" class="btn-text" @click="clearSavedKey = true">
                    更换或清除
                  </button>
                </div>
                <div class="key-input-wrap">
                  <input
                    v-model="apiKeyInput"
                    :type="showApiKey ? 'text' : 'password'"
                    autocomplete="off"
                    class="field-input"
                    :placeholder="
                      status?.main_model?.has_api_key && !clearSavedKey
                        ? '留空则继续使用已保存密钥'
                        : '粘贴你的 API Key'
                    "
                  />
                  <button
                    type="button"
                    class="key-toggle"
                    :aria-label="showApiKey ? '隐藏密钥' : '显示密钥'"
                    @click="showApiKey = !showApiKey"
                  >
                    <EyeOff v-if="showApiKey" :size="17" />
                    <Eye v-else :size="17" />
                  </button>
                </div>
                <span v-if="keyValidationHint" class="meta-line status-text-warn">{{ keyValidationHint }}</span>
              </div>
            </div>

            <!-- Collapsible Advanced Options -->
            <div class="advanced-section">
              <button
                type="button"
                class="btn-text"
                @click="showAdvanced = !showAdvanced"
              >
                <ChevronUp v-if="showAdvanced" :size="16" />
                <ChevronDown v-else :size="16" />
                <span>高级选项</span>
              </button>

              <div v-if="showAdvanced" class="advanced-body">
                <div class="form-grid">
                  <label class="field-group">
                    <span class="field-label">思考模式</span>
                    <select v-model="thinking" class="field-select">
                      <option value="enabled">enabled（V3 默认）</option>
                      <option value="auto">auto</option>
                      <option value="disabled">disabled</option>
                    </select>
                  </label>
                  <label class="field-group">
                    <span class="field-label">思考强度</span>
                    <select v-model="reasoningEffort" class="field-select">
                      <option value="high">high（V3 默认）</option>
                      <option value="low">low</option>
                      <option value="max">max</option>
                    </select>
                  </label>
                  <label class="field-group">
                    <span class="field-label">流式响应</span>
                    <select v-model="streamMode" class="field-select">
                      <option value="auto">auto（V3 默认）</option>
                      <option value="always">always</option>
                      <option value="never">never</option>
                    </select>
                  </label>
                  <label class="field-group">
                    <span class="field-label">单次请求超时（秒）</span>
                    <input v-model.number="timeoutSeconds" type="number" min="10" max="300" class="field-input" />
                  </label>
                </div>

                <label class="toggle-row">
                  <input v-model="enableGrowthModel" type="checkbox" />
                  <span>为后台成长单独使用一个模型（可选）</span>
                </label>

                <div v-if="enableGrowthModel" class="form-grid">
                  <label class="field-group">
                    <span class="field-label">模型类型</span>
                    <select v-model="growthFormat" class="field-select">
                      <option v-for="p in providers" :key="p.format" :value="p.format">
                        {{ p.label }}
                      </option>
                    </select>
                  </label>
                  <label class="field-group">
                    <span class="field-label">模型名称</span>
                    <input v-model="growthModelId" type="text" class="field-input" placeholder="例如 deepseek-reasoner" />
                  </label>
                  <label class="field-group">
                    <span class="field-label">接口地址（可选）</span>
                    <input v-model="growthBaseUrl" type="url" class="field-input" placeholder="留空则使用主模型地址" />
                  </label>
                  <label class="field-group">
                    <span class="field-label">API Key（可选）</span>
                    <input v-model="growthApiKey" type="password" autocomplete="off" class="field-input" placeholder="留空则使用主模型密钥" />
                  </label>
                </div>
              </div>
            </div>

            <div class="action-row">
              <button type="button" class="btn-secondary" @click="step = 'welcome'">
                <ArrowLeft :size="15" />
                上一步
              </button>
              <button
                type="button"
                class="btn-primary"
                :disabled="saving"
                @click="saveAndContinueToVerify"
              >
                <Loader2 v-if="saving" :size="15" class="spin" />
                <span>{{ saving ? '正在保存…' : '保存并继续' }}</span>
                <ArrowRight v-if="!saving" :size="15" />
              </button>
            </div>
          </div>
        </section>

        <!-- Step 3: Verification & Runtime Checklist -->
        <section v-if="step === 'verify'" class="setup-stack">
          <div class="m3-card">
            <div class="card-header">
              <div>
                <h2>连接检查</h2>
                <p class="meta-line">
                  当前配置：{{ status?.main_model.format }} · {{ status?.main_model.model }}<span v-if="status?.main_model.format !== 'local'"> · {{ status?.main_model.base_url }}</span>
                </p>
              </div>
              <button type="button" class="btn-secondary" @click="editModelConfig">
                修改配置
              </button>
            </div>

            <label class="toggle-row">
              <input v-model="verifyTools" type="checkbox" />
              <span>同时检查工具使用能力</span>
            </label>

            <div class="action-row">
              <button
                type="button"
                class="btn-primary"
                :disabled="testing"
                @click="runConnectionTest"
              >
                <Loader2 v-if="testing" :size="15" class="spin" />
                <RefreshCw v-else :size="15" />
                <span>{{ testing ? '正在逐项验证…' : testReport ? '重新测试连接' : '开始测试连接' }}</span>
              </button>
            </div>

            <ul v-if="testReport?.checks?.length" class="check-list">
              <li v-for="c in testReport.checks" :key="c.id" class="check-item">
                <CheckCircle2 v-if="c.status === 'passed'" :size="18" class="status-text-ok" />
                <XCircle v-else-if="c.status === 'failed'" :size="18" class="status-text-err" />
                <Circle v-else :size="18" class="meta-muted" />
                <div>
                  <p class="check-title">{{ c.label }}</p>
                  <p class="meta-line">{{ c.detail }}</p>
                </div>
              </li>
            </ul>
          </div>

          <div class="verify-grid">
            <div class="m3-card-tonal">
              <div class="card-header">
                <h2>运行环境检查</h2>
              </div>
              <ul class="check-list">
                <li v-for="rc in status?.runtime_checks || []" :key="rc.id" class="check-item">
                  <CheckCircle2 v-if="rc.status === 'passed'" :size="18" class="status-text-ok" />
                  <XCircle v-else :size="18" class="status-text-err" />
                  <div>
                    <p class="check-title">{{ rc.label }}</p>
                    <p class="meta-line">{{ rc.detail }}</p>
                  </div>
                </li>
              </ul>
            </div>

            <div class="m3-card">
              <div class="card-header">
                <h2>初始化完成清单</h2>
              </div>
              <ul class="check-list">
                <li v-for="item in status?.checklist || []" :key="item.id" class="check-item">
                  <CheckCircle2 v-if="item.status === 'done'" :size="18" class="status-text-ok" />
                  <XCircle v-else-if="item.status === 'failed'" :size="18" class="status-text-err" />
                  <Circle v-else :size="18" class="meta-muted" />
                  <div>
                    <p class="check-title">
                      {{ item.title }}
                      <span class="meta-muted">· {{ item.level === 'required' ? '必需' : '可选' }}</span>
                    </p>
                    <p class="meta-line">{{ item.detail }}</p>
                  </div>
                </li>
              </ul>
            </div>
          </div>

          <div class="action-row">
            <button type="button" class="btn-secondary" @click="editModelConfig">
              <ArrowLeft :size="15" />
              返回模型配置
            </button>
            <button
              type="button"
              class="btn-primary"
              :disabled="!status?.can_complete"
              @click="continueToProfile"
            >
              <span>{{ status?.can_complete ? '继续' : '请先完成连接检查' }}</span>
              <ArrowRight :size="15" />
            </button>
          </div>
        </section>


        <!-- Step 4: Basic Identity Profile -->
        <section v-if="step === 'profile'" class="setup-stack">
          <div class="m3-card">
            <div class="card-header">
              <div>
                <h2>她的基本身份</h2>
              </div>
            </div>

            <div class="form-grid">
              <label class="field-group">
                <span class="field-label">名字（必填）</span>
                <input v-model="profileName" type="text" class="field-input" maxlength="80" placeholder="Littly" />
              </label>
              <label class="field-group">
                <span class="field-label">昵称（可选）</span>
                <input v-model="profileNickname" type="text" class="field-input" maxlength="80" placeholder="例如：小璃" />
              </label>
              <label class="field-group field-full">
                <span class="field-label">生日（可选）</span>
                <input
                  ref="profileBirthDateInput"
                  v-model="profileBirthDate"
                  type="date"
                  class="field-input"
                  @input="syncBirthDateValidity"
                  @change="syncBirthDateValidity"
                  @keyup="queueBirthDateValiditySync"
                  @blur="syncBirthDateValidity"
                />
                <span v-if="profileBirthDateHint" class="meta-line status-text-warn">{{ profileBirthDateHint }}</span>
              </label>
            </div>

            <div class="card-settings-section">
              <CardSettingsEditor ref="cardEditor" @error="errorMsg = $event" />
            </div>

            <div class="action-row">
              <button type="button" class="btn-secondary" @click="step = 'verify'">
                <ArrowLeft :size="15" />
                返回验证
              </button>
              <button
                type="button"
                class="btn-primary"
                :disabled="savingProfile || Boolean(profileBirthDateHint)"
                @click="saveProfileAndContinue"
              >
                <Loader2 v-if="savingProfile" :size="15" class="spin" />
                <span>{{ savingProfile ? '正在保存…' : '保存并继续' }}</span>
                <ArrowRight v-if="!savingProfile" :size="15" />
              </button>
            </div>
          </div>
        </section>

        <!-- Step 5: Optional Initial Identity Conception -->
        <section v-if="step === 'identity'" class="setup-stack">
          <div class="m3-card">
            <div class="card-header">
              <div>
                <h2>初始身份设想（可选）</h2>
                <p class="meta-line">
                  写不写都可以；你确认过的内容才会成为她的起点。
                </p>
              </div>
            </div>

            <div class="field-group">
              <label class="field-label" for="identity-description">自由描述</label>
              <textarea
                id="identity-description"
                v-model="identityRaw"
                class="field-textarea identity-textarea"
                maxlength="12000"
                placeholder="例如：我希望她是一个安静、好奇、喜欢海的人。说话自然一点，不要像客服。我们可以像朋友一样慢慢熟悉。"
              ></textarea>
              <p class="meta-line">
                {{ identityRaw.length }}/12000 字
              </p>
            </div>

            <div class="action-row">
              <button type="button" class="btn-secondary" @click="step = 'profile'">
                <ArrowLeft :size="15" />
                返回基本身份
              </button>
              <button
                type="button"
                class="btn-primary"
                :disabled="parsingIdentity || completing"
                @click="parseIdentityDescription"
              >
                <Loader2 v-if="parsingIdentity" :size="15" class="spin" />
                <Sparkles v-else :size="15" />
                <span>{{ parsingIdentity ? '正在整理…' : '整理身份设想' }}</span>
              </button>
              <button type="button" class="btn-secondary" :disabled="completing" @click="skipIdentitySeed">
                <Loader2 v-if="completing" :size="15" class="spin" />
                先跳过
              </button>
            </div>
          </div>
        </section>

        <!-- Step 6: Review & Confirm Identity Seed -->
        <section v-if="step === 'review'" class="setup-stack">
          <div class="m3-card">
            <div class="card-header">
              <div>
                <h2>确认初始身份</h2>
                <p class="meta-line">
                  推测内容需要你勾选后才会保留；不想要的内容可以删除。
                </p>
              </div>
              <button type="button" class="btn-secondary" @click="step = 'identity'">
                修改描述
              </button>
            </div>

            <div class="field-group">
              <label class="field-label" for="identity-summary">整体概要</label>
              <textarea id="identity-summary" v-model="seedDraft!.summary" class="field-textarea seed-summary"></textarea>
            </div>

            <section class="profile-review" aria-label="基本信息">
              <h3>基本信息</h3>
              <div class="profile-facts">
                <div><span class="meta-muted">名字</span><strong>{{ profileName || 'Littly' }}</strong></div>
                <div><span class="meta-muted">昵称</span><strong>{{ profileNickname || '未设定' }}</strong></div>
                <div><span class="meta-muted">生日</span><strong>{{ profileBirthDate || '未设定' }}</strong></div>
              </div>
            </section>

            <div class="seed-sections">
              <section v-for="section in seedSections" :key="section.key" class="seed-section">
                <div class="seed-section-header">
                  <h3>{{ section.title }}</h3>
                  <span class="meta-muted">{{ section.items.length }} 项</span>
                </div>
                <p v-if="section.items.length === 0" class="meta-line">这一类还没有内容。</p>
                <article v-for="(item, index) in section.items" :key="section.key + '-' + index" class="seed-item">
                  <div class="seed-item-head">
                    <span class="seed-source" :class="'source-' + item.source">
                      {{ item.source === 'explicit' ? '你写的' : item.source === 'normalized' ? '整理的' : item.source === 'inferred' ? '推测' : '默认' }}
                    </span>
                    <button type="button" class="seed-remove" @click="removeSeedItem(section.key, index)">删除</button>
                  </div>
                  <textarea v-model="item.text" class="field-textarea seed-item-input"></textarea>
                  <p v-if="item.evidence" class="meta-line">依据：{{ item.evidence }}</p>
                  <label v-if="item.source === 'inferred'" class="toggle-row inferred-accept">
                    <input v-model="item.confirmed" type="checkbox" />
                    <span>保留这条推测</span>
                  </label>
                </article>
              </section>
            </div>

            <div v-if="seedDraft?.ambiguities?.length || seedDraft?.conflicts?.length || seedDraft?.not_specified?.length" class="seed-notes">
              <div v-if="seedDraft?.ambiguities?.length">
                <h3>仍然含糊</h3>
                <ul><li v-for="item in seedDraft.ambiguities" :key="'amb-' + item">{{ item }}</li></ul>
              </div>
              <div v-if="seedDraft?.conflicts?.length">
                <h3>可能的矛盾</h3>
                <ul><li v-for="item in seedDraft.conflicts" :key="'conf-' + item">{{ item }}</li></ul>
              </div>
              <div v-if="seedDraft?.not_specified?.length">
                <h3>尚未设定</h3>
                <ul><li v-for="item in seedDraft.not_specified" :key="'ns-' + item">{{ item }}</li></ul>
              </div>
            </div>

            <div class="action-row">
              <button type="button" class="btn-secondary" @click="step = 'identity'">
                <ArrowLeft :size="15" />
                返回修改
              </button>
              <button
                type="button"
                class="btn-primary"
                :disabled="confirmingSeed || completing"
                @click="confirmIdentitySeed"
              >
                <Loader2 v-if="confirmingSeed || completing" :size="15" class="spin" />
                <span>{{ confirmingSeed || completing ? '正在保存…' : '确认并完成初始化' }}</span>
                <ArrowRight v-if="!confirmingSeed && !completing" :size="15" />
              </button>
              <button type="button" class="btn-secondary" :disabled="completing" @click="skipIdentitySeed">
                放弃草稿，先跳过
              </button>
            </div>
          </div>
        </section>

        <!-- Step 7: Natural Handover -->
        <section v-if="step === 'ready'" class="m3-card-hero handover-card">
          <div class="handover-icon">
            <Sparkles :size="24" />
          </div>
          <h1>Littly 的生活空间已经准备好了</h1>
          <p class="page-subtitle">
            现在可以去和 {{ profileName || 'Littly' }} 打声招呼，或先看看她此刻的状态。
          </p>
          <div v-if="issuedOwnerToken" class="owner-token-card">
            <h2>请保存你的访问凭证</h2>
            <p class="prose">
              当前浏览器已自动填入。换浏览器或清理数据后，需要重新输入它。
            </p>
            <code class="owner-token-value">{{ issuedOwnerToken }}</code>
          </div>
          <div class="action-row">
            <button type="button" class="btn-primary" @click="enterSpace('/space/talk')">
              <span>开始第一次交谈</span>
              <ArrowRight :size="16" />
            </button>
            <button type="button" class="btn-secondary" @click="enterSpace('/')">
              先看看她的名片
            </button>
          </div>
        </section>
      </template>
    </div>
  </div>
</template>

<style scoped>
.setup-page {
  min-height: 100dvh;
  background-color: var(--md-surface);
  padding: 28px 24px 80px;
}

.setup-container {
  max-width: 960px;
  margin: 0 auto;
}

.setup-topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 28px;
  flex-wrap: wrap;
}

.setup-brand {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.setup-mark {
  width: 38px;
  height: 38px;
  border-radius: 14px;
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.setup-brand-name {
  font-size: var(--text-wordmark);
  font-weight: 700;
  letter-spacing: -0.025em;
}

.step-pills {
  display: flex;
  align-items: center;
  gap: 6px;
  background-color: var(--md-surface-low);
  padding: 4px;
  border-radius: var(--radius-pill);
  border: 1px solid var(--md-outline-variant);
}

.step-pill {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 7px 14px;
  border-radius: var(--radius-pill);
  font-size: var(--text-sm);
  font-weight: 500;
  color: var(--md-on-surface-variant);
  transition: background-color var(--dur-fast) var(--ease-emphasized), color var(--dur-fast) var(--ease-emphasized);
}

.step-pill.is-active {
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
  font-weight: 600;
}

.step-idx {
  width: 20px;
  height: 20px;
  border-radius: var(--radius-pill);
  background-color: var(--md-surface-lowest);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--text-sm);
}

.welcome-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 220px;
  gap: 32px;
  align-items: center;
}

.welcome-steps {
  margin-top: 24px;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 14px;
}

.mini-step {
  padding: 18px;
}

.mini-step h3 {
  margin-bottom: 6px;
}

.welcome-artwork {
  display: flex;
  justify-content: center;
  color: var(--md-primary);
}

.aura-svg {
  width: 200px;
  height: 200px;
}

.setup-stack {
  display: grid;
  gap: 20px;
}

.provider-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.provider-card {
  text-align: left;
  padding: 18px 20px;
  border-radius: var(--radius-md);
  border: 1px solid var(--md-outline-variant);
  background-color: var(--md-surface-low);
  display: grid;
  gap: 6px;
  transition: background-color var(--dur-fast) var(--ease-emphasized),
    border-color var(--dur-fast) var(--ease-emphasized);
}

.provider-card:hover {
  background-color: var(--md-surface-container);
}

.provider-card.is-selected {
  background-color: var(--md-primary-container);
  border-color: var(--md-primary);
  color: var(--md-on-primary-container);
}

.provider-top {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}

.shield-icon {
  color: var(--md-primary);
  flex-shrink: 0;
}

.form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
}

.field-group {
  display: grid;
  gap: 6px;
}

.field-full {
  grid-column: 1 / -1;
}

.field-label {
  font-size: var(--text-sm);
  font-weight: 600;
  color: var(--md-on-surface);
}

.saved-key-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px;
  border-radius: var(--radius-sm);
  background-color: var(--md-surface-low);
}

.key-input-wrap {
  position: relative;
  display: flex;
  align-items: center;
}

.key-input-wrap .field-input {
  padding-right: 44px;
}

.key-toggle {
  position: absolute;
  right: 8px;
  width: 34px;
  height: 34px;
  border-radius: var(--radius-pill);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--md-on-surface-variant);
}

.key-toggle:hover {
  background-color: var(--md-surface-container);
}

.advanced-section {
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid var(--md-outline-variant);
}

.advanced-body {
  margin-top: 16px;
  display: grid;
  gap: 16px;
}

.toggle-row {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  font-size: var(--text-sm);
  color: var(--md-on-surface);
  cursor: pointer;
}

.owner-token-card {
  margin: 22px 0;
  padding: 16px 18px;
  border-radius: var(--radius-md);
  border: 1px solid var(--md-outline-variant);
  background-color: var(--md-surface-lowest);
  text-align: left;
  display: grid;
  gap: 8px;
}

.owner-token-card h2 {
  font-size: var(--text-lg);
}

.owner-token-value {
  display: block;
  padding: 10px 12px;
  border-radius: var(--radius-sm);
  background-color: var(--md-surface-low);
  overflow-wrap: anywhere;
  user-select: all;
  font-size: var(--text-sm);
}

.action-row {
  margin-top: 24px;
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.verify-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 20px;
}

.check-list {
  list-style: none;
  padding: 0;
  margin-top: 18px;
  display: grid;
  gap: 14px;
}

.check-item {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}

.check-title {
  font-size: var(--text-body);
  font-weight: 500;
  color: var(--md-on-surface);
}

.handover-card {
  max-width: 680px;
  margin: 24px auto 0;
}

.handover-icon {
  width: 48px;
  height: 48px;
  border-radius: 16px;
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 18px;
}

.error-card {
  display: grid;
  gap: 14px;
  justify-items: start;
}


.identity-textarea {
  min-height: 180px;
}

.seed-summary {
  min-height: 72px;
}

.profile-review {
  margin-top: 18px;
  padding: 16px;
  border-radius: var(--radius-md);
  border: 1px solid var(--md-outline-variant);
  background-color: var(--md-surface-low);
}

.profile-facts {
  margin-top: 10px;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}

.profile-facts div {
  display: grid;
  gap: 4px;
}

.seed-sections {
  margin-top: 22px;
  display: grid;
  gap: 18px;
}

.seed-section {
  padding: 16px;
  border: 1px solid var(--md-outline-variant);
  border-radius: var(--radius-md);
  background-color: var(--md-surface-low);
  display: grid;
  gap: 12px;
}

.seed-section-header,
.seed-item-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.seed-item {
  padding: 12px;
  border-radius: var(--radius-sm);
  background-color: var(--md-surface-lowest);
  border: 1px solid var(--md-outline-variant);
  display: grid;
  gap: 8px;
}

.seed-item-input {
  min-height: 58px;
}

.seed-source {
  display: inline-flex;
  align-items: center;
  padding: 3px 9px;
  border-radius: var(--radius-pill);
  background-color: var(--md-surface-container);
  color: var(--md-on-surface-variant);
  font-size: var(--text-sm);
  font-weight: 600;
}

.seed-source.source-inferred {
  background-color: var(--md-tertiary-container);
  color: var(--md-on-tertiary-container);
}

.seed-source.source-explicit {
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
}

.seed-remove {
  border: 0;
  background: transparent;
  color: var(--md-on-surface-variant);
  font-size: var(--text-sm);
  cursor: pointer;
  padding: 4px 6px;
  border-radius: var(--radius-sm);
}

.seed-remove:hover {
  color: var(--status-err);
  background-color: var(--status-err-bg);
}

.inferred-accept {
  font-weight: 600;
}

.seed-notes {
  margin-top: 20px;
  padding: 16px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-low);
  display: grid;
  gap: 14px;
}

.seed-notes ul {
  margin: 8px 0 0;
  padding-left: 20px;
  color: var(--md-on-surface-variant);
}

.spin {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 820px) {
  .welcome-grid,
  .welcome-steps,
  .provider-grid,
  .form-grid,
  .verify-grid,
  .profile-facts {
    grid-template-columns: minmax(0, 1fr);
  }

  .welcome-artwork {
    display: none;
  }

  .setup-page {
    padding: 16px 14px 64px;
  }

  .step-pills {
    width: 100%;
    overflow-x: auto;
  }
}
</style>
