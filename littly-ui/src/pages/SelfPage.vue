<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ChevronDown, ChevronUp, Feather, History, Sprout } from 'lucide-vue-next'
import { api, ApiError } from '@/api/client'
import type { GrowthProposal, SelfRevision, SelfState } from '@/api/types'
import { parsePublicSelf } from '@/composables/useSelfParser'
import { authVersion, openEvidence, tokenDialogOpen } from '@/composables/useSession'
import { formatOutcomeLabel, formatPrecisionTime, isZeroTime } from '@/composables/useTimeFormat'

const loading = ref(true)
const needsAuth = ref(false)
const errorMsg = ref('')

const selfState = ref<SelfState | null>(null)
const proposals = ref<GrowthProposal[]>([])
const revisions = ref<SelfRevision[]>([])
const showBase = ref(false)
const showHistory = ref(false)

async function load() {
  loading.value = true
  needsAuth.value = false
  errorMsg.value = ''
  try {
    const [sRes, gRes, hRes] = await Promise.all([
      api.self(),
      api.growthProposals(),
      api.selfHistory(),
    ])
    selfState.value = sRes
    proposals.value = gRes
    revisions.value = hRes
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

const parsed = computed(() => parsePublicSelf(selfState.value?.public_addendum || ''))
const hasPublicAddendum = computed(() => Boolean(selfState.value?.public_addendum?.trim()))

onMounted(load)
watch(authVersion, load)
</script>

<template>
  <div class="page-container">
    <header class="page-header">
      <h1>她自己</h1>
      <p class="page-subtitle">
        这里只读呈现她公开的自我认知与成长回望，不是可编辑的角色设定面板；「没有改变」本身也是健康而诚实的成长结论。
      </p>
    </header>

    <div v-if="needsAuth" class="m3-card auth-card">
      <h2>需要访问凭证</h2>
      <p class="prose">当前实例开启了 Owner 令牌校验，配置后即可查看。</p>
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
          她目前只保留着最初的基础身份，还没有在长周期回顾中写下公开的自我补充。随着真实相处与反思，新的段落会自然沉淀在这里。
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
            <span>查看不可变基础身份（SELF Base）</span>
          </button>
          <p v-if="showBase" class="base-box prose">{{ selfState.immutable_base }}</p>
        </div>
      </section>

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
            目前还没有长周期的成长回顾记录。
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
                  证据 {{ evId.slice(0, 8) }}
                </button>
              </div>
            </li>
          </ul>
        </section>

        <section class="m3-card-tonal">
          <div class="card-header">
            <div class="card-title-group">
              <span class="card-icon"><History :size="17" /></span>
              <h2>版本脉络</h2>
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
          <p v-else class="meta-line">已记录 {{ revisions.length }} 个历史版本，可在需要时展开对照。</p>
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
