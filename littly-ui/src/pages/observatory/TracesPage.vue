<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, ApiError } from '@/api/client'
import type { TraceReplay, TraceSummary } from '@/api/types'
import { authVersion, tokenDialogOpen } from '@/composables/useSession'
import { formatPrecisionTime } from '@/composables/useTimeFormat'

const route = useRoute()
const loading = ref(true)
const loadingReplay = ref(false)
const error = ref('')
const needsAuth = ref(false)

const traces = ref<TraceSummary[]>([])
const selectedId = ref('')
const replay = ref<TraceReplay | null>(null)

async function loadList() {
  loading.value = true
  error.value = ''
  needsAuth.value = false
  try {
    traces.value = await api.traces(40)
    const queryId = typeof route.query.correlation_id === 'string' ? route.query.correlation_id : ''
    if (queryId) {
      await loadReplay(queryId)
    } else if (traces.value.length > 0 && !selectedId.value) {
      await loadReplay(traces.value[0].correlation_id)
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      needsAuth.value = true
      error.value = '推理链属于受控诊断证据。请粘贴初始化完成时一次性显示的 Owner 凭证；如果你显式使用 LITTLY_V3_OWNER_TOKEN 启动，也可以填写该 Bearer 令牌。'
    } else {
      error.value = err instanceof Error ? err.message : '读取推理链列表失败'
    }
  } finally {
    loading.value = false
  }
}

async function loadReplay(correlationId: string) {
  selectedId.value = correlationId
  loadingReplay.value = true
  try {
    replay.value = await api.reasoningTrace(correlationId)
  } catch (err) {
    replay.value = null
    error.value = err instanceof Error ? err.message : '读取推理链详情失败'
  } finally {
    loadingReplay.value = false
  }
}

async function deleteSelected() {
  if (!selectedId.value) return
  try {
    await api.deleteReasoningTrace(selectedId.value)
    replay.value = null
    selectedId.value = ''
    await loadList()
  } catch (err) {
    error.value = err instanceof Error ? err.message : '删除推理链失败'
  }
}

onMounted(loadList)
watch(authVersion, loadList)
</script>

<template>
  <div class="page-container">
    <header class="page-header">
      <h1>推理与工具调用回放</h1>
      <p class="page-subtitle">
        这是受控的模型诊断证据（非她的生活内容），用于对照检查推理内容、最终输出、脱敏/截断状态与工具执行结果。
      </p>
    </header>

    <div v-if="error" class="error-banner">
      <span>{{ error }}</span>
      <button v-if="needsAuth" type="button" class="inline-action" @click="tokenDialogOpen = true">
        填写凭证
      </button>
    </div>

    <div class="trace-layout">
      <aside class="trace-list-col">
        <h2>最近关联链</h2>
        <p v-if="loading" class="meta-line">正在读取...</p>
        <p v-else-if="traces.length === 0" class="empty-note">暂无推理链记录。</p>
        <ul v-else class="trace-list">
          <li v-for="item in traces" :key="item.correlation_id">
            <button
              type="button"
              class="trace-row-btn"
              :class="{ 'is-selected': selectedId === item.correlation_id }"
              @click="loadReplay(item.correlation_id)"
            >
              <div class="trace-id">{{ item.correlation_id }}</div>
              <div class="meta-muted">
                <span :class="item.status === 'error' ? 'status-text-err' : item.status === 'partial' ? 'status-text-warn' : 'status-text-ok'">
                  {{ item.status }}
                </span>
                · {{ item.model || 'unknown' }} · {{ item.rounds }} 轮 · {{ item.tool_count }} 工具
              </div>
              <div class="meta-muted">{{ formatPrecisionTime(item.started_at, 'exact') }}</div>
            </button>
          </li>
        </ul>
      </aside>

      <section class="trace-detail-col">
        <div v-if="selectedId" class="detail-head">
          <h2>链 {{ selectedId }}</h2>
          <button type="button" class="btn-secondary" @click="deleteSelected">
            删除此条诊断记录
          </button>
        </div>

        <p v-if="loadingReplay" class="meta-line">正在加载完整回放...</p>
        <p v-else-if="!replay" class="empty-note">从左侧选择一条关联链查看模型与工具调用细节。</p>

        <template v-else>
          <div
            v-for="call in replay.model_calls || []"
            :key="call.id"
            class="call-block"
          >
            <div class="call-meta meta-line">
              <span>第 {{ call.round }} 轮</span>
              <span> · {{ call.provider }} / {{ call.model }}</span>
              <span> · 状态 {{ call.status }}</span>
              <span v-if="call.reasoning_state"> · reasoning: {{ call.reasoning_state }}</span>
              <span v-if="call.usage?.total_tokens"> · {{ call.usage.total_tokens }} tokens</span>
              <span v-if="call.redacted" class="status-text-warn"> · 已脱敏</span>
              <span v-if="call.truncated" class="status-text-warn"> · 已截断</span>
            </div>

            <div v-if="call.error_message" class="error-banner">{{ call.error_message }}</div>

            <div v-if="call.reasoning_content" class="sub-block">
              <h3>模型推理过程（provider reasoning）</h3>
              <pre class="mono-block">{{ call.reasoning_content }}</pre>
            </div>

            <div v-if="call.content" class="sub-block">
              <h3>最终输出</h3>
              <pre class="mono-block">{{ call.content }}</pre>
            </div>
          </div>

          <div v-if="replay.tool_executions && replay.tool_executions.length > 0" class="tools-section">
            <h2>工具执行记录</h2>
            <div v-for="tool in replay.tool_executions" :key="tool.id" class="call-block">
              <div class="call-meta meta-line">
                <span>{{ tool.tool_name }}</span>
                <span> · 第 {{ tool.round }} 轮</span>
                <span> · {{ tool.status }}</span>
                <span v-if="tool.untrusted" class="status-text-warn"> · 外部不可信输入</span>
              </div>
              <div v-if="tool.arguments_json" class="sub-block">
                <h3>调用参数</h3>
                <pre class="mono-block">{{ JSON.stringify(tool.arguments_json, null, 2) }}</pre>
              </div>
              <div v-if="tool.result_content || tool.error_message" class="sub-block">
                <h3>执行结果</h3>
                <pre class="mono-block">{{ tool.result_content || tool.error_message }}</pre>
              </div>
            </div>
          </div>
        </template>
      </section>
    </div>
  </div>
</template>

<style scoped>
.inline-action {
  margin-left: 12px;
  font-size: var(--text-sm);
  font-weight: 600;
  text-decoration: underline;
  color: inherit;
}

.trace-layout {
  display: grid;
  grid-template-columns: 310px minmax(0, 1fr);
  gap: 40px;
  align-items: start;
}

.trace-list-col h2 {
  margin-bottom: 14px;
}

.trace-list {
  list-style: none;
  padding: 0;
  display: grid;
  gap: 4px;
}

.trace-row-btn {
  width: 100%;
  text-align: left;
  padding: 12px;
  border-radius: var(--radius-sm);
  border-left: 2px solid transparent;
  transition: background-color var(--dur-fast) var(--ease-emphasized), border-color var(--dur-fast) var(--ease-emphasized);
}

.trace-row-btn:hover,
.trace-row-btn.is-selected {
  background-color: var(--obs-bg-surface);
}

.trace-row-btn.is-selected {
  border-left-color: var(--md-primary);
}

.trace-id {
  font-family: var(--font-mono);
  font-size: var(--text-sm);
  color: var(--md-on-surface);
  word-break: break-all;
}

.detail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 18px;
  flex-wrap: wrap;
}

.call-block {
  padding: 18px 0;
  border-top: 1px solid var(--obs-border);
  display: grid;
  gap: 14px;
}

.sub-block h3 {
  margin-bottom: 8px;
  color: var(--md-on-surface-variant);
}

.tools-section {
  margin-top: 28px;
}

.tools-section h2 {
  margin-bottom: 12px;
}

@media (max-width: 900px) {
  .trace-layout {
    grid-template-columns: 1fr;
  }
}
</style>
