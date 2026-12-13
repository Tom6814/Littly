<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  ArrowRight,
  Bookmark,
  CheckCircle2,
  Clock,
  FileText,
  Sparkles,
  Target,
} from 'lucide-vue-next'
import { api, ApiError } from '@/api/client'
import type { Goal, NowState, RuntimeStatus, SourceEvent, WorkContract, WorkspaceItem } from '@/api/types'
import { authVersion, openEvidence, tokenDialogOpen } from '@/composables/useSession'
import { formatActivityLabel, formatPrecisionTime, formatRelativeTime, isZeroTime } from '@/composables/useTimeFormat'

const loading = ref(true)
const errorMsg = ref('')
const needsAuth = ref(false)

const nowState = ref<NowState | null>(null)
const status = ref<RuntimeStatus | null>(null)
const activities = ref<SourceEvent[]>([])
const goals = ref<Goal[]>([])
const workspace = ref<WorkspaceItem[]>([])
const selfProjects = ref<WorkContract[]>([])

async function load() {
  loading.value = true
  errorMsg.value = ''
  needsAuth.value = false
  try {
    const [nowRes, statusRes, actRes, goalRes, wsRes, acpRes] = await Promise.all([
      api.now(),
      api.status(),
      api.activities(10),
      api.goals('open'),
      api.workspace(),
      api.acpTasks(),
    ])
    nowState.value = nowRes
    status.value = statusRes
    activities.value = actRes
    goals.value = goalRes
    workspace.value = wsRes
    selfProjects.value = acpRes.filter(
      (t) => t.origin !== 'human_suggestion' && t.status !== 'cancelled',
    )
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      needsAuth.value = true
    } else {
      errorMsg.value = e instanceof Error ? e.message : '暂时无法连接到 Littly 的生活空间'
    }
  } finally {
    loading.value = false
  }
}

const currentHeadline = computed(() => {
  const doing = nowState.value?.doing?.trim()
  if (doing) return doing
  if (status.value?.activity === 'DREAM') return '她正在梦里整理最近的记忆'
  if (status.value?.activity === 'ENGAGED') return '她此刻在线，留意着这边的动静'
  return '她此刻安静地待在自己的生活空间里'
})

const currentMeta = computed(() => {
  const parts: string[] = []
  if (status.value?.activity) {
    parts.push(formatActivityLabel(status.value.activity))
  }
  if (nowState.value?.updated_at && !isZeroTime(nowState.value.updated_at)) {
    parts.push(`更新于 ${formatRelativeTime(nowState.value.updated_at)}`)
  }
  return parts.join(' · ')
})

onMounted(load)
watch(authVersion, load)
</script>

<template>
  <div class="page-container">
    <div v-if="needsAuth" class="m3-card auth-card">
      <h2>需要访问凭证</h2>
      <p class="prose">当前 V3 实例开启了 Owner 令牌校验，配置后即可查看 Littly 的生活空间。</p>
      <button type="button" class="btn-primary" @click="tokenDialogOpen = true">配置访问凭证</button>
    </div>

    <div v-else-if="errorMsg" class="error-banner">{{ errorMsg }}</div>

    <template v-else>
      <!-- Glisse + MD3 Opening Presence Hero -->
      <section class="m3-card-hero living-hero">
        <div class="hero-content">
          <div class="presence-pill">
            <span class="presence-dot" aria-hidden="true" />
            <span>{{ currentMeta || '此刻在线' }}</span>
          </div>
          <h1>{{ loading ? '正在感受她此刻的状态…' : currentHeadline }}</h1>
          <p v-if="nowState?.feeling" class="hero-feeling">{{ nowState.feeling }}</p>

          <ul v-if="nowState?.situation?.length" class="situation-row">
            <li v-for="(s, idx) in nowState.situation" :key="idx" class="situation-chip">
              {{ s }}
            </li>
          </ul>

          <div class="hero-actions">
            <RouterLink to="/talk" class="btn-primary">
              <span>和她聊聊</span>
              <ArrowRight :size="16" />
            </RouterLink>
            <RouterLink to="/chronicle" class="btn-secondary">
              看看记叙与人
            </RouterLink>
          </div>
        </div>

        <div class="hero-artwork" aria-hidden="true">
          <svg viewBox="0 0 200 200" fill="none" class="living-rings">
            <circle cx="100" cy="100" r="88" stroke="currentColor" stroke-opacity="0.14" stroke-width="1.5" />
            <circle cx="100" cy="100" r="62" stroke="currentColor" stroke-opacity="0.24" stroke-width="1.5" />
            <circle cx="100" cy="100" r="36" fill="currentColor" fill-opacity="0.12" />
            <circle cx="100" cy="100" r="13" fill="currentColor" />
          </svg>
        </div>
      </section>

      <!-- MD3 Asymmetric Bento Grid -->
      <div class="bento-grid">
        <!-- Main stream column -->
        <div class="bento-col">
          <section class="m3-card">
            <div class="card-header">
              <div class="card-title-group">
                <span class="card-icon"><Clock :size="17" /></span>
                <h2>近期经历</h2>
              </div>
              <span class="meta-muted">{{ activities.length }} 条记录</span>
            </div>

            <p v-if="loading" class="meta-line">加载中…</p>
            <p v-else-if="!activities.length" class="empty-note">
              最近还没有记下新的生活动态。你可以去和她聊几句，或等待她的自然生活节律产生新的记录。
            </p>
            <ol v-else class="timeline-list">
              <li v-for="item in activities" :key="item.id" class="timeline-row">
                <div class="timeline-dot" aria-hidden="true" />
                <div class="timeline-body">
                  <div class="timeline-meta">
                    <span class="meta-line">{{ formatPrecisionTime(item.occurred_at, item.time_precision) }}</span>
                    <button type="button" class="btn-text" @click="openEvidence(item.id)">
                      溯源
                    </button>
                  </div>
                  <p class="prose">{{ item.content }}</p>
                </div>
              </li>
            </ol>
          </section>

          <section class="m3-card-tonal">
            <div class="card-header">
              <div class="card-title-group">
                <span class="card-icon"><FileText :size="17" /></span>
                <h2>案头笔记</h2>
              </div>
              <span class="meta-muted">{{ workspace.length }} 份</span>
            </div>

            <p v-if="loading" class="meta-line">加载中…</p>
            <p v-else-if="!workspace.length" class="empty-note">
              案头上目前是空的。她写下的观察、草稿或从观测台放上来的工作笔记会安静地停在这里。
            </p>
            <ul v-else class="note-list">
              <li v-for="w in workspace" :key="w.id" class="note-card">
                <div class="note-top">
                  <h3>{{ w.title || w.kind }}</h3>
                  <span class="meta-muted">{{ formatRelativeTime(w.updated_at) }}</span>
                </div>
                <p class="prose">{{ w.content }}</p>
              </li>
            </ul>
          </section>
        </div>

        <!-- Secondary life rhythm column -->
        <aside class="bento-col">
          <section v-if="nowState?.open_loops?.length" class="m3-card-tonal">
            <div class="card-header">
              <div class="card-title-group">
                <span class="card-icon"><Bookmark :size="17" /></span>
                <h2>仍在心上的事</h2>
              </div>
            </div>
            <ul class="loop-list">
              <li v-for="(loop, idx) in nowState.open_loops" :key="idx" class="loop-item">
                {{ loop }}
              </li>
            </ul>
          </section>

          <section class="m3-card">
            <div class="card-header">
              <div class="card-title-group">
                <span class="card-icon"><Target :size="17" /></span>
                <h2>承诺与持续目标</h2>
              </div>
              <span class="meta-muted">{{ goals.length }} 项</span>
            </div>

            <p v-if="loading" class="meta-line">加载中…</p>
            <p v-else-if="!goals.length" class="empty-note">
              目前没有未完成的承诺或待跟进事项。
            </p>
            <ul v-else class="goal-list">
              <li v-for="g in goals" :key="g.id" class="goal-item">
                <div class="goal-top">
                  <CheckCircle2 :size="16" class="goal-bullet" />
                  <p class="goal-text">{{ g.text }}</p>
                </div>
                <div class="goal-meta">
                  <span class="meta-muted">{{ g.kind === 'commitment' ? '承诺' : '目标' }}</span>
                  <span v-if="g.due_at && !isZeroTime(g.due_at)" class="meta-muted">
                    · 截止 {{ formatPrecisionTime(g.due_at) }}
                  </span>
                  <button
                    v-if="g.source_event_id"
                    type="button"
                    class="btn-text"
                    @click="openEvidence(g.source_event_id)"
                  >
                    出处
                  </button>
                </div>
              </li>
            </ul>
          </section>

          <section v-if="selfProjects.length" class="m3-card-tonal">
            <div class="card-header">
              <div class="card-title-group">
                <span class="card-icon"><Sparkles :size="17" /></span>
                <h2>她自发推进的小事</h2>
              </div>
            </div>
            <ul class="goal-list">
              <li v-for="p in selfProjects" :key="p.id" class="goal-item">
                <p class="goal-text">{{ p.title || p.objective || p.goal || p.id }}</p>
                <p class="meta-muted">{{ p.status }} · {{ formatRelativeTime(p.updated_at || p.created_at) }}</p>
              </li>
            </ul>
          </section>
        </aside>
      </div>
    </template>
  </div>
</template>

<style scoped>
.auth-card {
  display: grid;
  gap: 14px;
  justify-items: start;
  max-width: 520px;
}

.living-hero {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 200px;
  gap: 28px;
  align-items: center;
  margin-bottom: 24px;
}

.presence-pill {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 5px 14px;
  border-radius: var(--radius-pill);
  background-color: var(--md-surface-lowest);
  border: 1px solid var(--md-outline-variant);
  font-size: var(--text-sm);
  font-weight: 500;
  color: var(--md-on-surface-variant);
  margin-bottom: 16px;
}

.presence-dot {
  width: 8px;
  height: 8px;
  border-radius: var(--radius-pill);
  background-color: var(--md-primary);
}

.hero-feeling {
  margin-top: 10px;
  font-size: var(--text-body);
  color: var(--md-on-surface-variant);
  max-width: 56ch;
}

.situation-row {
  list-style: none;
  padding: 0;
  margin-top: 14px;
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.situation-chip {
  padding: 4px 12px;
  border-radius: var(--radius-pill);
  background-color: var(--md-secondary-container);
  color: var(--md-on-secondary-container);
  font-size: var(--text-sm);
}

.hero-actions {
  margin-top: 22px;
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.hero-artwork {
  display: flex;
  justify-content: center;
  color: var(--md-primary);
}

.living-rings {
  width: 184px;
  height: 184px;
}

.bento-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr);
  gap: 20px;
  align-items: start;
}

.bento-col {
  display: grid;
  gap: 20px;
}

.timeline-list,
.note-list,
.goal-list,
.loop-list {
  list-style: none;
  padding: 0;
  display: grid;
  gap: 16px;
}

.timeline-row {
  display: grid;
  grid-template-columns: 10px minmax(0, 1fr);
  gap: 14px;
  align-items: start;
  padding-bottom: 16px;
  border-bottom: 1px solid var(--md-outline-variant);
}

.timeline-row:last-child {
  padding-bottom: 0;
  border-bottom: none;
}

.timeline-dot {
  width: 8px;
  height: 8px;
  margin-top: 8px;
  border-radius: var(--radius-pill);
  background-color: var(--md-primary);
}

.timeline-meta {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 4px;
}

.note-card {
  padding: 16px 18px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-lowest);
  border: 1px solid var(--md-outline-variant);
  display: grid;
  gap: 6px;
}

.note-top {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}

.loop-item {
  padding: 12px 16px;
  border-radius: var(--radius-sm);
  background-color: var(--md-surface-lowest);
  border-left: 3px solid var(--md-primary);
}

.goal-item {
  padding: 14px 16px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-low);
  display: grid;
  gap: 6px;
}

.goal-top {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}

.goal-bullet {
  color: var(--md-primary);
  margin-top: 4px;
  flex-shrink: 0;
}

.goal-text {
  color: var(--md-on-surface);
  font-weight: 500;
}

.goal-meta {
  padding-left: 26px;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

@media (max-width: 860px) {
  .living-hero,
  .bento-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .hero-artwork {
    display: none;
  }
}
</style>
