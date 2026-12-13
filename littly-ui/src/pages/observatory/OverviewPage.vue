<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { api, ApiError } from '@/api/client'
import type { BudgetSnapshot, RuntimeStatus, TraceHealth } from '@/api/types'
import { authVersion, tokenDialogOpen } from '@/composables/useSession'
import { formatPrecisionTime } from '@/composables/useTimeFormat'

const loading = ref(true)
const error = ref('')
const notice = ref('')
const needsAuth = ref(false)
const busyAction = ref('')

const status = ref<RuntimeStatus | null>(null)
const budget = ref<BudgetSnapshot | null>(null)
const traceHealth = ref<TraceHealth | null>(null)
const traceHealthError = ref('')

async function load() {
  loading.value = true
  error.value = ''
  traceHealthError.value = ''
  needsAuth.value = false
  try {
    const [s, b] = await Promise.all([api.status(), api.budget()])
    status.value = s
    budget.value = b
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      needsAuth.value = true
      error.value = '需要配置 Owner Bearer Token 才能查看运行时状态。'
    } else {
      error.value = err instanceof Error ? err.message : '加载运行概览失败'
    }
  } finally {
    loading.value = false
  }

  try {
    traceHealth.value = await api.reasoningHealth()
  } catch (err) {
    traceHealth.value = null
    if (err instanceof ApiError && err.status === 401) {
      traceHealthError.value = '推理链健康检查需要显式配置 Owner Bearer Token。'
    } else {
      traceHealthError.value = err instanceof Error ? err.message : '推理链存储不可用'
    }
  }
}

async function runAction(key: string, label: string, fn: () => Promise<unknown>) {
  busyAction.value = key
  notice.value = ''
  error.value = ''
  try {
    await fn()
    notice.value = `${label} 已执行完成。`
    await load()
  } catch (err) {
    error.value = err instanceof Error ? err.message : `${label} 执行失败`
  } finally {
    busyAction.value = ''
  }
}

onMounted(load)
watch(authVersion, load)
</script>

<template>
  <div class="page-container">
    <header class="page-header">
      <h1>运行概览</h1>
      <p class="page-subtitle">
        观测台与日常生活空间物理隔离，用于检查运行时健康、后台预算、游标与显式运维触发。
      </p>
    </header>

    <div v-if="error" class="error-banner">
      <span>{{ error }}</span>
      <button v-if="needsAuth" type="button" class="inline-action" @click="tokenDialogOpen = true">
        填写凭证
      </button>
    </div>

    <div v-if="notice" class="notice-banner">{{ notice }}</div>

    <section class="obs-section">
      <h2>核心运行时状态</h2>
      <p v-if="loading" class="meta-line">正在读取...</p>
      <div v-else-if="status && budget" class="obs-table-wrap">
        <table class="obs-table">
          <thead>
            <tr>
              <th>指标</th>
              <th>当前值</th>
              <th>说明</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>实例与节律</td>
              <td>{{ status.instance_id }} / {{ status.activity }}</td>
              <td>当前活动状态机（ENGAGED / IDLE / DORMANT / DREAM）</td>
            </tr>
            <tr>
              <td>后台 Token 预算</td>
              <td>{{ budget.background_tokens_today }} / {{ budget.daily_limit }}</td>
              <td>压力系数 {{ (budget.pressure * 100).toFixed(1) }}%</td>
            </tr>
            <tr>
              <td>今日主动打扰次数</td>
              <td>{{ budget.proactive_interruptions_today }}</td>
              <td>由门控 Gate 2 独立计数</td>
            </tr>
            <tr>
              <td>事件序列与 Dream 游标</td>
              <td>seq {{ status.latest_change_seq }} · dream {{ status.dream_cursor }}</td>
              <td>落后 {{ Math.max(0, status.latest_change_seq - status.dream_cursor) }} 条变更</td>
            </tr>
            <tr>
              <td>待定 Growth 影子提案</td>
              <td>{{ status.pending_growth_proposals }}</td>
              <td>正常成长修订默认自主应用，无需人工审批</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <section class="obs-section">
      <h2>推理链存储健康</h2>
      <p v-if="traceHealthError" class="meta-line status-text-warn">{{ traceHealthError }}</p>
      <div v-else-if="traceHealth" class="obs-table-wrap">
        <table class="obs-table">
          <tbody>
            <tr>
              <th>降级状态</th>
              <td :class="traceHealth.degraded ? 'status-text-err' : 'status-text-ok'">
                {{ traceHealth.degraded ? '已降级（存在写入失败）' : '正常' }}
              </td>
            </tr>
            <tr>
              <th>已持久化模型调用</th>
              <td>{{ traceHealth.persisted_model_calls ?? 0 }}</td>
            </tr>
            <tr>
              <th>写入失败计数</th>
              <td>model {{ traceHealth.model_write_failures ?? 0 }} · tool {{ traceHealth.tool_write_failures ?? 0 }}</td>
            </tr>
            <tr>
              <th>最近成功写入</th>
              <td>
                {{ traceHealth.last_model_write_success_at ? formatPrecisionTime(traceHealth.last_model_write_success_at, 'exact') : '暂无记录' }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <section class="obs-section">
      <h2>显式运维触发</h2>
      <p class="meta-line action-note">
        这些操作用于调试和验证后台慢循环，不影响日常生活界面的自然节律。
      </p>
      <div class="action-row">
        <button
          type="button"
          class="btn-secondary"
          :disabled="Boolean(busyAction)"
          @click="runAction('tick', 'Life Tick', api.triggerLifeTick)"
        >
          {{ busyAction === 'tick' ? '执行中...' : '触发一次 Life Tick' }}
        </button>
        <button
          type="button"
          class="btn-secondary"
          :disabled="Boolean(busyAction)"
          @click="runAction('dream', 'Dream 记忆整理', api.triggerDream)"
        >
          {{ busyAction === 'dream' ? '执行中...' : '执行一次 Dream' }}
        </button>
        <button
          type="button"
          class="btn-secondary"
          :disabled="Boolean(busyAction)"
          @click="runAction('growth', 'Growth 成长回顾', api.triggerGrowth)"
        >
          {{ busyAction === 'growth' ? '执行中...' : '执行一次 Growth' }}
        </button>
        <button
          type="button"
          class="btn-secondary"
          :disabled="Boolean(busyAction)"
          @click="runAction('rebuild', '重建投影索引', api.rebuildProjections)"
        >
          {{ busyAction === 'rebuild' ? '执行中...' : '重建投影索引' }}
        </button>
      </div>
    </section>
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

.notice-banner {
  padding: 12px 16px;
  border-left: 2px solid var(--status-ok);
  background-color: var(--md-primary-container);
  color: var(--status-ok);
  font-size: var(--text-sm);
  margin-bottom: 20px;
}

.obs-section {
  margin-bottom: 40px;
}

.obs-section h2 {
  margin-bottom: 14px;
}

.action-note {
  margin-bottom: 14px;
}

.action-row {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}
</style>
