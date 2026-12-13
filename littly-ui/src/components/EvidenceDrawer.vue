<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { X, ArrowUpRight } from 'lucide-vue-next'
import { api, ApiError } from '@/api/client'
import type { EventRevision, SourceEvent } from '@/api/types'
import { activeEvidenceEventId, closeEvidence } from '@/composables/useSession'
import { formatPrecisionTime } from '@/composables/useTimeFormat'

const router = useRouter()
const loading = ref(false)
const error = ref('')
const event = ref<SourceEvent | null>(null)
const revisions = ref<EventRevision[]>([])

watch(activeEvidenceEventId, async (id) => {
  if (!id) {
    event.value = null
    revisions.value = []
    error.value = ''
    return
  }
  loading.value = true
  error.value = ''
  try {
    const res = await api.eventById(id)
    event.value = res.event
    revisions.value = res.revisions || []
  } catch (err) {
    event.value = null
    revisions.value = []
    if (err instanceof ApiError && err.status === 403) {
      error.value = '这条原始记录属于当前受众范围之外的私密材料，日常空间不予展开。'
    } else if (err instanceof ApiError && err.status === 404) {
      error.value = '未找到这条原始事件记录。'
    } else {
      error.value = err instanceof Error ? err.message : '加载原始事件失败'
    }
  } finally {
    loading.value = false
  }
})

function openTraceInObservatory(correlationId: string) {
  closeEvidence()
  router.push({ path: '/observatory/traces', query: { correlation_id: correlationId } })
}

function audienceLabel(scope?: string): string {
  switch (scope) {
    case 'agent_public':
      return '公开可见'
    case 'dyad_private':
      return '双方私密对话'
    case 'group_shared':
      return '群组共享'
    case 'agent_private':
      return '内心私密'
    default:
      return scope || '未标注'
  }
}
</script>

<template>
  <Teleport to="body">
    <div v-if="activeEvidenceEventId" class="drawer-backdrop" @click.self="closeEvidence">
      <aside class="drawer-panel" role="dialog" aria-label="原始事件证据">
        <div class="drawer-header">
          <h2>原始事件溯源</h2>
          <button class="icon-close" type="button" aria-label="关闭" @click="closeEvidence">
            <X :size="18" />
          </button>
        </div>

        <div class="drawer-body">
          <p v-if="loading" class="meta-line">正在读取原始事件...</p>
          <div v-else-if="error" class="error-banner">{{ error }}</div>
          <template v-else-if="event">
            <dl class="evidence-meta">
              <div>
                <dt>事件编号</dt>
                <dd>{{ event.id }}</dd>
              </div>
              <div>
                <dt>发生时间</dt>
                <dd>{{ formatPrecisionTime(event.occurred_at, event.time_precision) }}</dd>
              </div>
              <div>
                <dt>记录时间</dt>
                <dd>{{ formatPrecisionTime(event.recorded_at, 'exact') }}</dd>
              </div>
              <div>
                <dt>类型与来源</dt>
                <dd>{{ event.kind || 'event' }} · {{ event.channel || 'local' }} · {{ event.actor_id || event.role || 'unknown' }}</dd>
              </div>
              <div>
                <dt>可见范围</dt>
                <dd>{{ audienceLabel(event.audience_scope) }}</dd>
              </div>
            </dl>

            <div class="evidence-content">
              <h3>原始内容</h3>
              <p class="prose">{{ event.content || '（无正文内容）' }}</p>
            </div>

            <div v-if="revisions.length > 0" class="evidence-section">
              <h3>修订记录</h3>
              <ul class="revision-list">
                <li v-for="rev in revisions" :key="rev.id">
                  <div class="meta-line">
                    {{ rev.kind }} · {{ formatPrecisionTime(rev.created_at, 'exact') }}
                  </div>
                  <p v-if="rev.reason">{{ rev.reason }}</p>
                  <p v-if="rev.content">{{ rev.content }}</p>
                </li>
              </ul>
            </div>

            <div v-if="event.correlation_id" class="evidence-footer">
              <button
                type="button"
                class="btn-text"
                @click="openTraceInObservatory(event.correlation_id)"
              >
                <span>在观测台查看本次推理链</span>
                <ArrowUpRight :size="15" />
              </button>
            </div>
          </template>
        </div>
      </aside>
    </div>
  </Teleport>
</template>

<style scoped>
.drawer-backdrop {
  position: fixed;
  inset: 0;
  z-index: 60;
  background-color: var(--backdrop-scrim);
  display: flex;
  justify-content: flex-end;
}

.drawer-panel {
  width: min(460px, 100vw);
  height: 100%;
  background-color: var(--md-surface-lowest);
  border-left: 1px solid var(--md-outline-variant);
  border-radius: var(--radius-xl) 0 0 var(--radius-xl);
  box-shadow: var(--glisse-shadow-md);
  display: flex;
  flex-direction: column;
}

.drawer-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 22px 26px;
  border-bottom: 1px solid var(--md-outline-variant);
}

.icon-close {
  width: 36px;
  height: 36px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border-radius: var(--radius-pill);
  color: var(--md-on-surface-variant);
  transition: background-color var(--dur-fast) var(--ease-emphasized), color var(--dur-fast) var(--ease-emphasized);
}

.icon-close:hover {
  background-color: var(--md-surface-container);
  color: var(--md-on-surface);
}

.drawer-body {
  padding: 24px 26px;
  overflow-y: auto;
  flex: 1;
}

.evidence-meta {
  margin: 0 0 24px;
  display: grid;
  gap: 12px;
  padding: 18px 20px;
  background-color: var(--md-surface-low);
  border-radius: var(--radius-md);
}

.evidence-meta > div {
  display: grid;
  grid-template-columns: 84px minmax(0, 1fr);
  gap: 12px;
  font-size: var(--text-sm);
}

.evidence-meta dt {
  color: var(--md-on-surface-variant);
}

.evidence-meta dd {
  margin: 0;
  color: var(--md-on-surface);
  word-break: break-word;
}

.evidence-content h3,
.evidence-section h3 {
  margin-bottom: 10px;
}

.evidence-section {
  margin-top: 24px;
  padding-top: 20px;
  border-top: 1px solid var(--md-outline-variant);
}

.revision-list {
  list-style: none;
  padding: 0;
  display: grid;
  gap: 14px;
}

.evidence-footer {
  margin-top: 28px;
  padding-top: 16px;
  border-top: 1px solid var(--md-outline-variant);
}
</style>
