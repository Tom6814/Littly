<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { Loader2, Send } from 'lucide-vue-next'
import { api, ApiError } from '@/api/client'
import type { HistoryMessage } from '@/api/types'
import { authVersion, openEvidence, tokenDialogOpen } from '@/composables/useSession'
import { formatPrecisionTime } from '@/composables/useTimeFormat'

interface DisplayTurn extends HistoryMessage {
  localState?: 'sending' | 'failed'
}

function shouldShowTimePulse(prev?: string, cur?: string): boolean {
  if (!cur) return false
  if (!prev) return true
  return Math.abs(new Date(cur).getTime() - new Date(prev).getTime()) >= 15 * 60 * 1000
}

const turns = ref<DisplayTurn[]>([])
const draft = ref('')
const loading = ref(true)
const sending = ref(false)
const needsAuth = ref(false)
const errorMsg = ref('')
const listEnd = ref<HTMLElement | null>(null)
const pollCursor = ref(0)
let pollTimer: number | null = null
let presenceTimer: number | null = null

function scrollToBottom() {
  nextTick(() => {
    listEnd.value?.scrollIntoView({ behavior: 'smooth', block: 'end' })
  })
}

async function loadHistory() {
  loading.value = true
  needsAuth.value = false
  errorMsg.value = ''
  try {
    const items = await api.history('local', 80)
    turns.value = items
    scrollToBottom()
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      needsAuth.value = true
    } else {
      errorMsg.value = e instanceof Error ? e.message : '加载对话记录失败'
    }
  } finally {
    loading.value = false
  }
}

async function reportPresence(state: 'active' | 'idle') {
  try {
    await api.putPresence({
      person_id: 'owner',
      channel: 'local',
      state,
      detail: state === 'active' ? '在生活空间交谈' : '离开交谈页',
    })
  } catch {
    // Non-blocking
  }
}

async function pollOutbound() {
  if (needsAuth.value) return
  try {
    const res = await api.pollChannel(pollCursor.value)
    if (res.next > pollCursor.value) {
      pollCursor.value = res.next
    }
    if (res.messages?.length) {
      for (const m of res.messages) {
        const body = m.content || ''
        if (!body) continue
        const already = turns.value.some((t) => t.content === body && t.role === 'assistant')
        if (!already) {
          turns.value.push({
            id: `poll-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
            role: 'assistant',
            content: body,
            occurred_at: m.created_at || new Date().toISOString(),
            time_precision: 'exact',
          })
        }
      }
      scrollToBottom()
    }
  } catch {
    // Silent retry
  }
}

async function sendMessage() {
  const text = draft.value.trim()
  if (!text || sending.value) return
  errorMsg.value = ''
  sending.value = true

  const reqKey = `web-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
  const optimistic: DisplayTurn = {
    id: `pending-${reqKey}`,
    role: 'user',
    content: text,
    occurred_at: new Date().toISOString(),
    time_precision: 'exact',
    localState: 'sending',
  }
  turns.value.push(optimistic)
  draft.value = ''
  scrollToBottom()

  try {
    const reply = await api.chat({
      content: text,
      conversation_id: 'local',
      request_key: reqKey,
      conversation_type: 'private',
      channel: 'web',
      actor_id: 'local-console-owner',
      peer_id: 'local-console-owner',
    })
    optimistic.localState = undefined
    const replyText = reply.assistant_event?.content || reply.response?.content
    if (replyText) {
      turns.value.push({
        id: reply.assistant_event?.id || `reply-${reqKey}`,
        role: 'assistant',
        content: replyText,
        occurred_at: reply.assistant_event?.occurred_at || new Date().toISOString(),
        time_precision: 'exact',
        correlation_id: reply.turn?.correlation_id,
      })
    }
    const fresh = await api.history('local', 80)
    if (fresh.length) {
      turns.value = fresh
    }
    scrollToBottom()
  } catch (e) {
    optimistic.localState = 'failed'
    draft.value = text
    errorMsg.value = e instanceof Error ? e.message : '发送失败，内容已保留在输入框中'
  } finally {
    sending.value = false
  }
}

async function forgetTurn(turn: DisplayTurn) {
  if (!turn.id || turn.id.startsWith('pending-') || turn.id.startsWith('poll-')) return
  const ok = window.confirm('确定请她淡忘这句话吗？原始记录将通过追加修订标记为不可见。')
  if (!ok) return
  try {
    await api.reviseEvent({
      event_id: turn.id,
      kind: 'tombstone',
      reason: 'owner requested forget from talk',
    })
    turns.value = turns.value.filter((t) => t.id !== turn.id)
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '操作失败'
  }
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    sendMessage()
  }
}

onMounted(() => {
  loadHistory()
  reportPresence('active')
  pollTimer = window.setInterval(pollOutbound, 3000)
  presenceTimer = window.setInterval(() => reportPresence('active'), 60000)
})

onUnmounted(() => {
  if (pollTimer) clearInterval(pollTimer)
  if (presenceTimer) clearInterval(presenceTimer)
  reportPresence('idle')
})

watch(authVersion, loadHistory)
</script>

<template>
  <div class="page-container talk-page">
    <header class="page-header">
      <h1>交谈</h1>
      <p class="page-subtitle">自然的对话留白，支持原始事件溯源与单条温和遗忘。</p>
    </header>

    <div v-if="needsAuth" class="m3-card auth-card">
      <h2>需要访问凭证</h2>
      <p class="prose">当前后端需要 Owner 令牌，配置后即可继续交谈。</p>
      <button type="button" class="btn-primary" @click="tokenDialogOpen = true">配置访问凭证</button>
    </div>

    <template v-else>
      <div v-if="errorMsg" class="error-banner">{{ errorMsg }}</div>

      <div class="m3-card talk-surface">
        <div class="turn-stream">
          <p v-if="loading" class="meta-line">正在读取对话记录…</p>
          <div v-else-if="!turns.length" class="empty-talk">
            <p class="prose">还没有开始聊。像平常一样打个招呼，或说说今天遇到的事。</p>
          </div>

          <template v-for="(turn, idx) in turns" :key="turn.id">
            <div
              v-if="shouldShowTimePulse(idx > 0 ? turns[idx - 1].occurred_at : undefined, turn.occurred_at)"
              class="time-pulse"
            >
              <span>{{ formatPrecisionTime(turn.occurred_at, turn.time_precision) }}</span>
            </div>

            <article class="turn-row" :class="turn.role === 'user' ? 'is-user' : 'is-littly'">
              <div class="turn-bubble" :class="turn.role === 'user' ? 'bubble-user' : 'bubble-littly'">
                <p class="turn-content">{{ turn.content }}</p>
              </div>
              <div class="turn-footer">
                <span class="meta-muted">{{ turn.role === 'user' ? '你' : 'Littly' }}</span>
                <span v-if="turn.localState === 'sending'" class="meta-muted">· 发送中</span>
                <span v-if="turn.localState === 'failed'" class="meta-line status-text-err">· 未送达</span>
                <button
                  v-if="!turn.id.startsWith('pending-') && !turn.id.startsWith('poll-')"
                  type="button"
                  class="turn-action"
                  @click="openEvidence(turn.id)"
                >
                  溯源
                </button>
                <button
                  v-if="turn.role === 'user' && !turn.id.startsWith('pending-')"
                  type="button"
                  class="turn-action"
                  @click="forgetTurn(turn)"
                >
                  请她忘掉这句
                </button>
              </div>
            </article>
          </template>

          <div v-if="sending" class="typing-indicator">
            <Loader2 :size="15" class="spin" />
            <span>Littly 正在回应…</span>
          </div>
          <div ref="listEnd" />
        </div>

        <form class="composer-bar" @submit.prevent="sendMessage">
          <textarea
            v-model="draft"
            class="composer-input"
            rows="2"
            placeholder="写点什么给她…（Enter 发送，Shift + Enter 换行）"
            :disabled="sending"
            @keydown="onKeydown"
          />
          <button
            type="submit"
            class="btn-primary send-btn"
            :disabled="sending || !draft.trim()"
          >
            <Send :size="15" />
            <span>发送</span>
          </button>
        </form>
      </div>
    </template>
  </div>
</template>

<style scoped>
.talk-page {
  max-width: 860px;
}

.auth-card {
  display: grid;
  gap: 14px;
  justify-items: start;
}

.talk-surface {
  padding: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  min-height: 62dvh;
}

.turn-stream {
  flex: 1;
  padding: 28px 28px 20px;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.empty-talk {
  padding: 40px 12px;
  text-align: center;
  color: var(--md-on-surface-variant);
}

.time-pulse {
  display: flex;
  justify-content: center;
  margin: 8px 0;
}

.time-pulse span {
  padding: 4px 12px;
  border-radius: var(--radius-pill);
  background-color: var(--md-surface-low);
  font-size: var(--text-sm);
  color: var(--md-on-surface-variant);
}

.turn-row {
  display: flex;
  flex-direction: column;
  gap: 5px;
  max-width: 82%;
}

.turn-row.is-user {
  align-self: flex-end;
  align-items: flex-end;
}

.turn-row.is-littly {
  align-self: flex-start;
  align-items: flex-start;
}

.turn-bubble {
  padding: 14px 18px;
  border-radius: 20px;
  white-space: pre-wrap;
  word-break: break-word;
}

.bubble-littly {
  background-color: var(--md-surface-low);
  color: var(--md-on-surface);
  border-bottom-left-radius: 6px;
}

.bubble-user {
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
  border-bottom-right-radius: 6px;
}

.turn-content {
  line-height: 1.68;
}

.turn-footer {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 4px;
}

.turn-action {
  font-size: var(--text-sm);
  color: var(--md-outline);
  transition: color var(--dur-fast) var(--ease-emphasized);
}

.turn-action:hover {
  color: var(--md-primary);
}

.typing-indicator {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 8px 14px;
  border-radius: var(--radius-pill);
  background-color: var(--md-surface-low);
  color: var(--md-on-surface-variant);
  font-size: var(--text-sm);
  align-self: flex-start;
}

.composer-bar {
  display: flex;
  align-items: flex-end;
  gap: 12px;
  padding: 16px 20px;
  background-color: var(--md-surface-low);
  border-top: 1px solid var(--md-outline-variant);
}

.composer-input {
  flex: 1;
  border: 1px solid var(--md-outline-variant);
  border-radius: 18px;
  background-color: var(--md-surface-lowest);
  padding: 11px 16px;
  resize: none;
  line-height: 1.55;
}

.composer-input:focus {
  outline: none;
  border-color: var(--md-primary);
}

.send-btn {
  flex-shrink: 0;
}

.spin {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 767px) {
  .turn-stream {
    padding: 18px 14px;
  }

  .turn-row {
    max-width: 92%;
  }

  .composer-bar {
    padding: 12px;
  }
}
</style>
