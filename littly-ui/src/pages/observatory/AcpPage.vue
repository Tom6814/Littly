<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { api } from '@/api/client'
import type { ChangeReceipt, SourceEvent, WorkContract } from '@/api/types'
import { authVersion } from '@/composables/useSession'
import { formatPrecisionTime } from '@/composables/useTimeFormat'

const loading = ref(true)
const error = ref('')
const stepping = ref(false)

const tasks = ref<WorkContract[]>([])
const selectedId = ref('')
const detail = ref<{ task: WorkContract; receipts: ChangeReceipt[]; activities: SourceEvent[] } | null>(null)
const artifactText = ref('')
const artifactTruncated = ref(false)

async function loadTasks() {
  loading.value = true
  error.value = ''
  try {
    tasks.value = await api.acpTasks()
    if (tasks.value.length > 0 && !selectedId.value) {
      await selectTask(tasks.value[0].id)
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : '加载 ACP 契约列表失败'
  } finally {
    loading.value = false
  }
}

async function selectTask(id: string) {
  selectedId.value = id
  artifactText.value = ''
  artifactTruncated.value = false
  try {
    detail.value = await api.acpDetail(id)
    if (detail.value.task.output_artifact) {
      try {
        const art = await api.acpArtifact(id)
        artifactText.value = art.content
        artifactTruncated.value = art.truncated
      } catch {
        // artifact may not exist yet
      }
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : '读取契约详情失败'
  }
}

async function stepTask() {
  if (!selectedId.value || stepping.value) return
  stepping.value = true
  error.value = ''
  try {
    await api.stepAcpTask(selectedId.value)
    await loadTasks()
    await selectTask(selectedId.value)
  } catch (err) {
    error.value = err instanceof Error ? err.message : '单步推进失败'
  } finally {
    stepping.value = false
  }
}

onMounted(loadTasks)
watch(authVersion, loadTasks)
</script>

<template>
  <div class="page-container">
    <header class="page-header">
      <h1>ACP 工作契约</h1>
      <p class="page-subtitle">
        查看自主工作契约、变更回执与沙箱产物。按照 ADR-0006，风险分级用于隔离、预算与审计，而非默认审批流。
      </p>
    </header>

    <div v-if="error" class="error-banner">{{ error }}</div>

    <div class="acp-layout">
      <aside class="acp-list-col">
        <h2>工作契约列表</h2>
        <p v-if="loading" class="meta-line">正在读取...</p>
        <p v-else-if="tasks.length === 0" class="empty-note">当前没有 ACP 工作契约。</p>
        <ul v-else class="task-list">
          <li v-for="t in tasks" :key="t.id">
            <button
              type="button"
              class="task-btn"
              :class="{ 'is-selected': selectedId === t.id }"
              @click="selectTask(t.id)"
            >
              <div class="task-title">{{ t.title || t.objective || t.goal || t.id }}</div>
              <div class="meta-muted">
                {{ t.status }} · {{ t.risk_tier || 'sandbox' }} · {{ t.origin || 'self_initiated' }}
              </div>
            </button>
          </li>
        </ul>
      </aside>

      <section class="acp-detail-col">
        <template v-if="detail">
          <div class="detail-head">
            <div>
              <h2>{{ detail.task.title || detail.task.id }}</h2>
              <p class="meta-line">
                状态 {{ detail.task.status }} · 风险层级 {{ detail.task.risk_tier || 'sandbox' }} · 来源 {{ detail.task.origin || 'self_initiated' }}
              </p>
            </div>
            <button type="button" class="btn-secondary" :disabled="stepping" @click="stepTask">
              {{ stepping ? '推进中...' : '单步调试推进' }}
            </button>
          </div>

          <p v-if="detail.task.objective || detail.task.goal" class="prose objective-line">
            {{ detail.task.objective || detail.task.goal }}
          </p>

          <div v-if="detail.receipts.length > 0" class="sub-section">
            <h3>变更回执</h3>
            <div class="obs-table-wrap">
              <table class="obs-table">
                <thead>
                  <tr>
                    <th>动作</th>
                    <th>摘要</th>
                    <th>时间</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="r in detail.receipts" :key="r.id">
                    <td>{{ r.action || 'step' }}</td>
                    <td>{{ r.summary || r.artifact_path || r.id }}</td>
                    <td>{{ formatPrecisionTime(r.created_at, 'exact') }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>

          <div v-if="artifactText" class="sub-section">
            <h3>
              产物预览
              <span v-if="artifactTruncated" class="meta-muted">（已截断）</span>
            </h3>
            <pre class="mono-block">{{ artifactText }}</pre>
          </div>
        </template>
        <p v-else class="empty-note">选择一条工作契约查看回执与产物。</p>
      </section>
    </div>
  </div>
</template>

<style scoped>
.acp-layout {
  display: grid;
  grid-template-columns: 310px minmax(0, 1fr);
  gap: 40px;
  align-items: start;
}

.acp-list-col h2 {
  margin-bottom: 14px;
}

.task-list {
  list-style: none;
  padding: 0;
  display: grid;
  gap: 4px;
}

.task-btn {
  width: 100%;
  text-align: left;
  padding: 12px;
  border-radius: var(--radius-sm);
  border-left: 2px solid transparent;
  transition: background-color var(--dur-fast) var(--ease-emphasized), border-color var(--dur-fast) var(--ease-emphasized);
}

.task-btn:hover,
.task-btn.is-selected {
  background-color: var(--obs-bg-surface);
}

.task-btn.is-selected {
  border-left-color: var(--md-primary);
}

.task-title {
  font-weight: 500;
  color: var(--md-on-surface);
}

.detail-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}

.objective-line {
  margin-bottom: 24px;
}

.sub-section {
  margin-top: 24px;
}

.sub-section h3 {
  margin-bottom: 10px;
}

@media (max-width: 900px) {
  .acp-layout {
    grid-template-columns: 1fr;
  }
}
</style>
