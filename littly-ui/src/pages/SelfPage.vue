<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ChevronDown, ChevronUp, Feather, History, Sprout } from 'lucide-vue-next'
import { api, ApiError } from '@/api/client'
import type { GrowthProposal, IdentityProfile, IdentitySeedResponse, IdentitySeedItem, SelfRevision, SelfState } from '@/api/types'
import { parsePublicSelf } from '@/composables/useSelfParser'
import { authVersion, openEvidence, tokenDialogOpen } from '@/composables/useSession'
import { formatOutcomeLabel, formatPrecisionTime, isZeroTime } from '@/composables/useTimeFormat'

const loading = ref(true)
const needsAuth = ref(false)
const errorMsg = ref('')

const selfState = ref<SelfState | null>(null)
const proposals = ref<GrowthProposal[]>([])
const revisions = ref<SelfRevision[]>([])
const identityProfile = ref<IdentityProfile | null>(null)
const identitySeed = ref<IdentitySeedResponse | null>(null)
const showBase = ref(false)
const showHistory = ref(false)
const showProfileEdit = ref(false)
const savingProfile = ref(false)
const profileNotice = ref('')
const profileError = ref('')
const profileForm = ref({ name: '', nickname: '', birth_date: '' })

async function load() {
  loading.value = true
  needsAuth.value = false
  errorMsg.value = ''
  try {
    const [sRes, gRes, hRes, pRes, seedRes] = await Promise.all([
      api.self(),
      api.growthProposals(),
      api.selfHistory(),
      api.getIdentityProfile(),
      api.getIdentitySeed(),
    ])
    selfState.value = sRes
    proposals.value = gRes
    revisions.value = hRes
    identityProfile.value = pRes
    identitySeed.value = seedRes
    profileForm.value = {
      name: pRes.name || 'Littly',
      nickname: pRes.nickname || '',
      birth_date: pRes.birth_date || '',
    }
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      needsAuth.value = true
    } else {
      errorMsg.value = e instanceof Error ? e.message : '读取自我认知失败'
    }
  } finally {
    loading.value = false
  }
}


const seedSections = computed(() => {
  const seed = identitySeed.value?.seed
  if (!seed) return [] as { key: string; label: string; items: IdentitySeedItem[] }[]
  return [
    { key: 'identity', label: '身份核心', items: seed.identity || [] },
    { key: 'background', label: '初始背景', items: seed.background || [] },
    { key: 'personality_tendencies', label: '性格倾向', items: seed.personality_tendencies || [] },
    { key: 'interests', label: '兴趣方向', items: seed.interests || [] },
    { key: 'expression_style', label: '表达方式', items: seed.expression_style || [] },
    { key: 'relationship_starting_point', label: '关系起点', items: seed.relationship_starting_point || [] },
    { key: 'values_and_boundaries', label: '价值与边界', items: seed.values_and_boundaries || [] },
  ].filter((section) => section.items.length > 0)
})

function seedSourceLabel(source?: string): string {
  if (source === 'explicit') return '你写的'
  if (source === 'normalized') return '整理的'
  if (source === 'inferred') return '推测'
  if (source === 'system') return '默认'
  return '未标注'
}

function validOptionalBirthDate(value: string): boolean {
  const trimmed = value.trim()
  if (!trimmed) return true
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(trimmed)
  if (!match) return false
  const date = new Date(Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3])))
  return date.getUTCFullYear() === Number(match[1]) && date.getUTCMonth() === Number(match[2]) - 1 && date.getUTCDate() === Number(match[3])
}

async function saveProfile() {
  profileNotice.value = ''
  profileError.value = ''
  if (!profileForm.value.name.trim()) {
    profileError.value = '名字不能为空。'
    return
  }
  if (!validOptionalBirthDate(profileForm.value.birth_date)) {
    profileError.value = '生日必须留空，或填写完整且真实存在的 YYYY-MM-DD 日期。'
    return
  }
  savingProfile.value = true
  try {
    const saved = await api.saveIdentityProfile({
      name: profileForm.value.name.trim(),
      nickname: profileForm.value.nickname.trim(),
      birth_date: profileForm.value.birth_date.trim(),
    })
    identityProfile.value = saved
    profileNotice.value = '基本身份已更新。'
    showProfileEdit.value = false
  } catch (err) {
    profileError.value = err instanceof Error ? err.message : '保存基本身份失败'
  } finally {
    savingProfile.value = false
  }
}

const parsed = computed(() => parsePublicSelf(selfState.value?.public_addendum || ''))
const hasPublicAddendum = computed(() => Boolean(selfState.value?.public_addendum?.trim()))

onMounted(load)
watch(authVersion, load)
</script>

<template>
  <div class="page-container">
    <header class="page-header">
      <h1>她自己</h1>
    </header>

    <div v-if="needsAuth" class="m3-card auth-card">
      <h2>需要访问凭证</h2>
      <p class="prose">请输入访问凭证后继续。</p>
      <button type="button" class="btn-primary" @click="tokenDialogOpen = true">配置访问凭证</button>
    </div>

    <div v-else-if="errorMsg" class="error-banner">{{ errorMsg }}</div>

    <template v-else>
      <section class="m3-card-hero self-hero">
        <div class="card-header">
          <div class="card-title-group">
            <span class="card-icon"><Feather :size="17" /></span>
            <h2>公开的自我认知</h2>
          </div>
          <span v-if="selfState" class="meta-line">
            版本 v{{ selfState.version }}
            <span v-if="selfState.updated_at && !isZeroTime(selfState.updated_at)">
              · 更新于 {{ formatPrecisionTime(selfState.updated_at) }}
            </span>
          </span>
        </div>

        <p v-if="loading" class="meta-line">加载中…</p>
        <p v-else-if="!hasPublicAddendum" class="empty-note">
          她还没有写下新的自我补充。
        </p>

        <div v-else class="self-sections">
          <div v-for="sec in parsed" :key="sec.title" class="self-block">
            <h3>{{ sec.title }}</h3>
            <p class="prose quote-first-person">{{ sec.body }}</p>
          </div>
        </div>

        <div v-if="selfState?.immutable_base" class="disclosure-row">
          <button type="button" class="btn-text" @click="showBase = !showBase">
            <ChevronUp v-if="showBase" :size="16" />
            <ChevronDown v-else :size="16" />
            <span>查看初始身份</span>
          </button>
          <p v-if="showBase" class="base-box prose">{{ selfState.immutable_base }}</p>
        </div>
      </section>

      <div class="identity-grid">
        <section class="m3-card">
          <div class="card-header">
            <div class="card-title-group">
              <span class="card-icon"><Feather :size="17" /></span>
              <h2>基本身份</h2>
            </div>
            <button type="button" class="btn-text" @click="showProfileEdit = !showProfileEdit">
              {{ showProfileEdit ? '收起编辑' : '编辑' }}
            </button>
          </div>
          <p class="meta-line">
            {{ identityProfile?.name || 'Littly' }}
            <span v-if="identityProfile?.nickname"> · 亲近称呼 {{ identityProfile.nickname }}</span>
            <span v-if="identityProfile?.birth_date"> · 生日 {{ identityProfile.birth_date }}</span>
            <span v-else> · 生日未设定</span>
          </p>
          <div v-if="profileNotice" class="notice-inline">{{ profileNotice }}</div>
          <div v-if="profileError" class="error-banner">{{ profileError }}</div>
          <form v-if="showProfileEdit" class="profile-edit" @submit.prevent="saveProfile">
            <label>
              <span>名字</span>
              <input v-model="profileForm.name" class="field-input" required />
            </label>
            <label>
              <span>昵称（可留空）</span>
              <input v-model="profileForm.nickname" class="field-input" />
            </label>
            <label>
              <span>生日（可留空，YYYY-MM-DD）</span>
              <input v-model="profileForm.birth_date" class="field-input" placeholder="2003-11-02" />
            </label>
            <button type="submit" class="btn-primary" :disabled="savingProfile">
              {{ savingProfile ? '保存中…' : '保存基本身份' }}
            </button>
          </form>
        </section>

        <section class="m3-card-tonal">
          <div class="card-header">
            <div class="card-title-group">
              <span class="card-icon"><Sprout :size="17" /></span>
              <h2>初始身份</h2>
            </div>
          </div>
          <p v-if="!identitySeed?.found || !identitySeed.seed" class="empty-note">
            她现在使用默认起点。
          </p>
          <template v-else>
            <p class="prose">{{ identitySeed.seed.summary }}</p>
            <div class="seed-groups">
              <div v-for="section in seedSections" :key="section.key" class="seed-group">
                <h3>{{ section.label }}</h3>
                <ul>
                  <li v-for="(item, index) in section.items" :key="section.key + index">
                    <span class="seed-source">{{ seedSourceLabel(item.source) }}</span>
                    <span>{{ item.text }}</span>
                  </li>
                </ul>
              </div>
            </div>
            </template>
        </section>
      </div>

      <div class="self-grid">
        <section class="m3-card">
          <div class="card-header">
            <div class="card-title-group">
              <span class="card-icon"><Sprout :size="17" /></span>
              <h2>成长回望</h2>
            </div>
            <span class="meta-muted">{{ proposals.length }} 次回顾</span>
          </div>

          <p v-if="loading" class="meta-line">加载中…</p>
          <p v-else-if="!proposals.length" class="empty-note">
            目前还没有成长回顾。
          </p>
          <ul v-else class="proposal-list">
            <li v-for="p in proposals" :key="p.id" class="proposal-card">
              <div class="proposal-top">
                <span class="outcome-pill">{{ formatOutcomeLabel(p.outcome) }}</span>
                <span class="meta-muted">{{ formatPrecisionTime(p.created_at) }}</span>
              </div>
              <p class="prose">{{ p.observation || p.summary || '本次回顾未记录额外说明。' }}</p>
              <div v-if="p.evidence_event_ids?.length" class="evidence-links">
                <button
                  v-for="evId in p.evidence_event_ids.slice(0, 3)"
                  :key="evId"
                  type="button"
                  class="btn-text"
                  @click="openEvidence(evId)"
                >
                  出处
                </button>
              </div>
            </li>
          </ul>
        </section>

        <section class="m3-card-tonal">
          <div class="card-header">
            <div class="card-title-group">
              <span class="card-icon"><History :size="17" /></span>
              <h2>历史版本</h2>
            </div>
            <button type="button" class="btn-text" @click="showHistory = !showHistory">
              {{ showHistory ? '收起' : `展开 (${revisions.length})` }}
            </button>
          </div>

          <p v-if="!revisions.length" class="empty-note">目前仅存在初始版本。</p>
          <ul v-else-if="showHistory" class="proposal-list">
            <li v-for="r in revisions" :key="r.version" class="revision-card">
              <div class="proposal-top">
                <h3>v{{ r.version }}</h3>
                <span class="meta-muted">{{ formatPrecisionTime(r.created_at) }}</span>
              </div>
              <p v-if="r.summary" class="prose">{{ r.summary }}</p>
              <p v-else-if="r.diff_from_previous" class="meta-line">{{ r.diff_from_previous }}</p>
            </li>
          </ul>
        </section>
      </div>
    </template>
  </div>
</template>

<style scoped>
.auth-card {
  display: grid;
  gap: 14px;
  justify-items: start;
}

.self-hero {
  margin-bottom: 22px;
}

.self-sections {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 16px;
}

.self-block {
  padding: 18px 20px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-lowest);
  border: 1px solid var(--md-outline-variant);
  display: grid;
  gap: 10px;
}

.disclosure-row {
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid var(--md-outline-variant);
}

.base-box {
  margin-top: 12px;
  padding: 14px 18px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-lowest);
  border: 1px solid var(--md-outline-variant);
}

.identity-grid {
  display: grid;
  grid-template-columns: minmax(0, 0.9fr) minmax(0, 1.1fr);
  gap: 20px;
  align-items: start;
  margin-bottom: 20px;
}

.profile-edit {
  margin-top: 14px;
  display: grid;
  gap: 12px;
}

.profile-edit label {
  display: grid;
  gap: 6px;
  font-size: var(--text-sm);
  color: var(--md-on-surface-variant);
}

.seed-groups {
  display: grid;
  gap: 12px;
  max-height: 360px;
  overflow: auto;
}

.seed-group {
  padding: 12px 14px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-lowest);
  border: 1px solid var(--md-outline-variant);
}

.seed-group ul {
  list-style: none;
  padding: 0;
  display: grid;
  gap: 8px;
}

.seed-source {
  display: inline-block;
  margin-right: 8px;
  padding: 2px 8px;
  border-radius: var(--radius-pill);
  background-color: var(--md-secondary-container);
  color: var(--md-on-secondary-container);
  font-size: var(--text-xs);
}

.notice-inline {
  margin-top: 10px;
  color: var(--status-ok);
  font-size: var(--text-sm);
}

.self-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.3fr) minmax(0, 0.9fr);
  gap: 20px;
  align-items: start;
}

.proposal-list {
  list-style: none;
  padding: 0;
  display: grid;
  gap: 14px;
}

.proposal-card {
  padding: 16px 18px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-low);
  display: grid;
  gap: 8px;
}

.revision-card {
  padding: 14px 16px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-lowest);
  border: 1px solid var(--md-outline-variant);
  display: grid;
  gap: 6px;
}

.proposal-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.outcome-pill {
  padding: 3px 10px;
  border-radius: var(--radius-pill);
  background-color: var(--md-secondary-container);
  color: var(--md-on-secondary-container);
  font-size: var(--text-sm);
  font-weight: 500;
}

.evidence-links {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

@media (max-width: 860px) {
  .self-sections,
  .self-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>

@media (max-width: 900px) {
  .identity-grid,
  .self-sections,
  .self-grid {
    grid-template-columns: 1fr;
  }
}
