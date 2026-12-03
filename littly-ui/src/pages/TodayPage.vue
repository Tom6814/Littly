<script setup lang="ts">
/**
 * 今天 —— 打开产品先看见她在过什么日子，而不是一张等你输入的空白聊天框。
 *
 * 数据只来自一个正式接口 `GET /littly/api/today`（不经全局 shim）：
 * 真实活动、真实产物、真实目标与心跳。
 * 页面不推断「她正在思考」：没在做事就写没在做事，失败就写失败。
 */
import { computed, onMounted, ref } from 'vue'
import {
  Badge,
  Button,
  CalloutBanner,
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
  InlineLoadingRow,
  PageShell,
  SettingsSection,
  SettingsRow,
} from '@felinic/ui'
import { RefreshCw } from 'lucide-vue-next'
import { request } from '@/api/client'

interface Activity {
  id: string
  kind?: string
  title?: string
  status?: string
  summary?: string
  progress?: number
  artifact_ids?: string[]
  started_at?: string
  ended_at?: string
}

interface Goal {
  evidence_ids?: string[]
  id: string
  title?: string
  status?: string
  progress?: number
  next_step?: string
  evidence_count?: number
  updated_at?: string
}

interface Artifact {
  id: string
  title?: string
  path?: string
  bytes?: number
  kind?: string
}

interface Approval {
  id: string
  command?: string
  reason?: string
  status?: string
  created_at?: string
  resolved_at?: string
  output?: string
}

interface TodayPayload {
  person?: { display_name?: string; name?: string; timezone?: string } | null
  runtime?: {
    energy?: number
    mood?: number
    social_need?: number
    satiety?: number
    attention?: string
    current_activity_id?: string
  }
  health?: Record<string, unknown>
  next_heartbeat?: { paused?: boolean; next_at?: string; next_in?: string; self?: { reason?: string } } | null
  activities?: Activity[]
  goals?: Goal[]
  approvals?: Approval[]
  approval_history?: Approval[]
  artifacts?: Artifact[]
  counts?: Record<string, number>
}

const data = ref<TodayPayload | null>(null)
const loading = ref(false)
const error = ref('')

const name = computed(() => data.value?.person?.display_name || data.value?.person?.name || '她')
const runtime = computed(() => data.value?.runtime ?? {})
const activities = computed(() => data.value?.activities ?? [])
const goals = computed(() => data.value?.goals ?? [])
const approvals = computed(() => data.value?.approvals ?? [])
const artifactById = computed(() => {
  const map: Record<string, Artifact> = {}
  for (const a of data.value?.artifacts ?? []) map[a.id] = a
  return map
})
const approvalHistory = computed(() => data.value?.approval_history ?? [])
const approvalBusy = ref('')
const approvalError = ref('')
const current = computed(() =>
  activities.value.find((a) => a.status === 'running' || a.status === 'paused') ?? null,
)
const nextBeat = computed(() => data.value?.next_heartbeat ?? null)
const recent = computed(() =>
  activities.value.filter((a) => a.status !== 'running' && a.status !== 'paused').slice(0, 6),
)

const STATUS_LABEL: Record<string, string> = {
  planned: '计划中',
  running: '正在做',
  paused: '暂停',
  done: '做完了',
  failed: '没做成',
  cancelled: '取消',
}

function statusText(status?: string): string {
  return STATUS_LABEL[status ?? ''] ?? '状态未知'
}

function fmtTime(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleString()
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    data.value = await request<TodayPayload>('/littly/api/today')
  } catch (e) {
    error.value = e instanceof Error ? e.message : '读取失败'
    data.value = null
  } finally {
    loading.value = false
  }
}

function artifactsOf(ids?: string[]): Artifact[] {
  return (ids ?? []).map((id) => artifactById.value[id]).filter((a): a is Artifact => Boolean(a))
}

function rawUrl(path?: string): string {
  return `/littly/api/files/raw?path=${encodeURIComponent(path ?? '')}`
}

async function resolveApproval(a: Approval, approve: boolean): Promise<void> {
  approvalBusy.value = a.id
  approvalError.value = ''
  try {
    await request(`/littly/api/approvals/${encodeURIComponent(a.id)}/${approve ? 'approve' : 'deny'}`, {
      method: 'POST',
    })
  } catch (e) {
    approvalError.value = e instanceof Error ? e.message : '处理失败'
  } finally {
    // A command may have finished even when its response was lost. Refresh
    // authoritative results without silently offering the same approval again.
    await load()
    approvalBusy.value = ''
  }
}

function approvalStatus(status?: string): string {
  return ({ executing: '正在执行', approved: '执行成功', denied: '已拒绝', failed: '执行失败', unknown: '执行结果未知' } as Record<string, string>)[status ?? ''] ?? '状态未知'
}

onMounted(load)
</script>

<template>
  <PageShell
    :title="`今天 · ${name}`"
    description="她有自己的生活。你可以从这里看看她最近在做什么；没有人找她的时候，她也照常过日子。"
  >
    <template #actions>
      <Button variant="outline" :loading="loading" @click="load">
        <RefreshCw />
        刷新
      </Button>
    </template>

    <CalloutBanner v-if="error" tone="destructive" :description="`今天的信息没有读出来：${error}`" size="sm" />

    <InlineLoadingRow v-else-if="loading && !data" surface="tab" size="md">
      正在读取她今天的生活…
    </InlineLoadingRow>

    <Empty v-else-if="!data">
      <EmptyHeader>
        <EmptyTitle>还没有她的记录</EmptyTitle>
        <EmptyDescription>服务已经连上，但还没有可供显示的生活记录。</EmptyDescription>
      </EmptyHeader>
    </Empty>

    <div v-else class="today">
      <CalloutBanner v-if="approvalError" tone="destructive" :description="`审批请求没有正常完成：${approvalError}。请查看下方执行记录，确认结果后再决定下一步。`" size="sm" />
      <section v-if="approvals.length" class="card approval-card">
        <h3>需要你决定</h3>
        <div v-for="a in approvals" :key="a.id" class="approval">
          <p class="activity-title">{{ a.reason || '她想执行一条命令' }}</p>
          <pre class="approval-command"><code>{{ a.command }}</code></pre>
          <p class="muted">
            <span v-if="a.created_at">提出于 {{ fmtTime(a.created_at) }} · </span>
            允许会立刻在她的工作台执行这条命令；拒绝则什么都不会发生。
          </p>
          <div class="row">
            <Button
              variant="destructive"
              size="sm"
              :loading="approvalBusy === a.id"
              :disabled="Boolean(approvalBusy)"
              @click="resolveApproval(a, true)"
            >
              允许执行
            </Button>
            <Button
              variant="outline"
              size="sm"
              :disabled="Boolean(approvalBusy)"
              @click="resolveApproval(a, false)"
            >
              拒绝
            </Button>
          </div>
        </div>
      </section>

      <SettingsSection v-if="approvalHistory.length" title="最近的审批记录">
        <SettingsRow v-for="a in approvalHistory" :key="a.id" :label="a.reason || '命令审批'" :description="`${approvalStatus(a.status)} · ${fmtTime(a.resolved_at || a.created_at)}`" align="start">
          <template #content>
            <p>{{ a.reason || '命令审批' }} · {{ approvalStatus(a.status) }}</p>
            <p v-if="a.status === 'unknown'">进程在执行期间中断，命令可能已经产生影响；请先检查产物，不要直接重复执行。</p>
            <details>
              <summary>查看命令与结果</summary>
              <pre class="whitespace-pre-wrap break-all"><code>{{ a.command }}</code></pre>
              <pre v-if="a.output" class="whitespace-pre-wrap break-all">{{ a.output }}</pre>
              <p v-else>{{ a.status === 'executing' ? '执行尚未返回结果，稍后刷新查看。' : a.status === 'denied' ? '命令未执行。' : '没有文本输出。' }}</p>
            </details>
          </template>
        </SettingsRow>
      </SettingsSection>

      <section class="card">
        <h3>她手头的事</h3>
        <template v-if="current">
          <p class="activity-title">{{ current.title || '未命名的事' }}</p>
          <p class="muted">
            {{ statusText(current.status) }}
            <span v-if="current.started_at"> · 从 {{ fmtTime(current.started_at) }} 开始</span>
          </p>
          <p v-if="current.summary" class="muted">{{ current.summary }}</p>
        </template>
        <p v-else class="muted">
          现在没有在做的事。
          <span v-if="runtime.attention">她的注意力：{{ runtime.attention }}</span>
        </p>
      </section>

      <section v-if="goals.length" class="card">
        <h3>她在推进的事</h3>
        <ul class="list">
          <li v-for="g in goals" :key="g.id">
            <div class="row">
              <span class="activity-title">{{ g.title || '未命名的目标' }}</span>
              <Badge variant="outline" size="sm">{{ g.progress ?? 0 }}%</Badge>
            </div>
            <p v-if="g.next_step" class="muted">下一步：{{ g.next_step }}</p>
            <p v-else class="muted">还没想好下一步。</p>
            <p v-if="g.evidence_ids?.length" class="artifacts">
              <a
                v-for="art in artifactsOf(g.evidence_ids)"
                :key="art.id"
                class="artifact-link"
                :href="rawUrl(art.path)"
                target="_blank"
                rel="noopener"
              >{{ art.title || art.path }}</a>
            </p>
            <p v-else-if="g.evidence_count" class="muted">{{ g.evidence_count }} 个产物作证据</p>
          </li>
        </ul>
      </section>

      <section class="card">
        <h3>最近做过的事</h3>
        <p v-if="recent.length === 0" class="muted">还没有已经结束的活动。</p>
        <ul v-else class="list">
          <li v-for="a in recent" :key="a.id">
            <div class="row">
              <span class="activity-title">{{ a.title || '未命名的事' }}</span>
              <Badge :variant="a.status === 'failed' ? 'destructive' : a.status === 'done' ? 'secondary' : 'outline'" size="sm">
                {{ statusText(a.status) }}
              </Badge>
            </div>
            <p v-if="a.summary" class="muted">{{ a.summary }}</p>
            <p class="muted">
              <span v-if="a.started_at">{{ fmtTime(a.started_at) }}</span>
              <span v-if="a.artifact_ids?.length">
                · {{ a.artifact_ids.length }} 个产物<template v-if="artifactsOf(a.artifact_ids).length">：</template>
              </span>
            </p>
            <p v-if="artifactsOf(a.artifact_ids).length" class="artifacts">
              <a
                v-for="art in artifactsOf(a.artifact_ids)"
                :key="art.id"
                class="artifact-link"
                :href="rawUrl(art.path)"
                target="_blank"
                rel="noopener"
              >{{ art.title || art.path }}</a>
            </p>
          </li>
        </ul>
      </section>

      <section class="card">
        <h3>她的状态</h3>
        <div class="stats">
          <div><span class="muted">精力</span><strong>{{ runtime.energy ?? '—' }}</strong></div>
          <div><span class="muted">心情</span><strong>{{ runtime.mood ?? '—' }}</strong></div>
          <div><span class="muted">社交需要</span><strong>{{ runtime.social_need ?? '—' }}</strong></div>
          <div><span class="muted">饱腹</span><strong>{{ runtime.satiety ?? '—' }}</strong></div>
        </div>
        <p class="muted">
          <span v-if="nextBeat?.next_at">
            下一次自己醒来：{{ fmtTime(nextBeat.next_at) }}<span v-if="nextBeat.next_in">（{{ nextBeat.next_in }} 后）</span>
          </span>
          <span v-else>她还不会自己醒来：心跳没有启用，或还没有安排。</span>
        </p>
      </section>
    </div>
  </PageShell>
</template>

<style scoped>
.today {
  display: grid;
  gap: 16px;
}
.card {
  border: 1px solid var(--dsw-alias-border, #e5e7eb);
  border-radius: 12px;
  padding: 16px;
}
.card h3 {
  margin: 0 0 8px;
  font-size: 15px;
}
.activity-title {
  margin: 0;
  font-weight: 600;
}
.muted {
  margin: 4px 0 0;
  color: var(--dsw-alias-text-secondary, #6b7280);
  font-size: 13px;
}
.list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 12px;
}
.row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.approval {
  display: grid;
  gap: 8px;
  padding: 12px 0;
  border-top: 1px solid var(--dsw-alias-border, #e5e7eb);
}
.approval:first-of-type {
  border-top: 0;
  padding-top: 4px;
}
.approval-command {
  margin: 0;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--dsw-alias-bg-secondary, #f3f4f6);
  overflow-x: auto;
  font-size: 12px;
}
.approval .row {
  justify-content: flex-start;
}
.artifacts {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 4px 0 0;
}
.artifact-link {
  font-size: 12px;
  color: var(--dsw-alias-text-link, #2563eb);
  text-decoration: underline;
}
.stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 8px;
}
.stats div {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
</style>
