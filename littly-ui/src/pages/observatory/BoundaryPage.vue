<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { api } from '@/api/client'
import type { ChannelAccount, Person, SelfRevision, SourceEvent } from '@/api/types'
import { authVersion } from '@/composables/useSession'
import { formatPrecisionTime } from '@/composables/useTimeFormat'

const error = ref('')
const notice = ref('')

// Break-Glass
const bgReason = ref('')
const bgLimit = ref(10)
const bgLoading = ref(false)
const bgAuditId = ref('')
const bgItems = ref<SourceEvent[]>([])

// SELF rollback
const selfRevisions = ref<SelfRevision[]>([])
const rollbackVersion = ref<number>(0)
const rollbackReason = ref('')
const rollingBack = ref(false)

// Channel Account binding
const people = ref<Person[]>([])
const bindPersonId = ref('owner')
const bindChannel = ref('local')
const bindExternalId = ref('')
const bindVerified = ref(true)
const accounts = ref<ChannelAccount[]>([])

async function loadMeta() {
  try {
    const [revs, ppl] = await Promise.all([api.selfHistory(), api.people()])
    selfRevisions.value = revs
    people.value = ppl
    if (ppl.length > 0 && !ppl.some((p) => p.id === bindPersonId.value)) {
      bindPersonId.value = ppl[0].id
    }
    await loadAccounts(bindPersonId.value)
  } catch (err) {
    error.value = err instanceof Error ? err.message : '加载边界元数据失败'
  }
}

async function loadAccounts(personId: string) {
  if (!personId) return
  try {
    accounts.value = await api.personAccounts(personId)
  } catch {
    accounts.value = []
  }
}

async function submitBreakGlass() {
  if (!bgReason.value.trim()) return
  bgLoading.value = true
  error.value = ''
  try {
    const res = await api.breakGlass(bgReason.value.trim(), bgLimit.value)
    bgAuditId.value = res.audit_event_id
    bgItems.value = res.items || []
    notice.value = `已写入审计事件 ${res.audit_event_id} 并展开受限窗口。`
  } catch (err) {
    error.value = err instanceof Error ? err.message : 'Break-Glass 请求失败'
  } finally {
    bgLoading.value = false
  }
}

async function submitRollback() {
  if (!rollbackReason.value.trim()) return
  rollingBack.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.rollbackSelf(rollbackVersion.value, rollbackReason.value.trim())
    notice.value = `SELF 已回滚至版本 v${rollbackVersion.value}。`
    rollbackReason.value = ''
    await loadMeta()
  } catch (err) {
    error.value = err instanceof Error ? err.message : '回滚失败'
  } finally {
    rollingBack.value = false
  }
}

async function submitBindAccount() {
  if (!bindPersonId.value || !bindChannel.value.trim() || !bindExternalId.value.trim()) return
  error.value = ''
  notice.value = ''
  try {
    await api.bindAccount({
      person_id: bindPersonId.value,
      channel: bindChannel.value.trim(),
      external_id: bindExternalId.value.trim(),
      verified: bindVerified.value,
    })
    bindExternalId.value = ''
    notice.value = '渠道账号绑定已保存。'
    await loadAccounts(bindPersonId.value)
  } catch (err) {
    error.value = err instanceof Error ? err.message : '绑定渠道账号失败'
  }
}

onMounted(loadMeta)
watch(authVersion, loadMeta)
watch(bindPersonId, (id) => void loadAccounts(id))
</script>

<template>
  <div class="page-container">
    <header class="page-header">
      <h1>边界、审计与故障恢复</h1>
      <p class="page-subtitle">
        Owner 拥有数据边界、身份绑定与紧急恢复权限，所有特权查阅都会先落盘审计事件。
      </p>
    </header>

    <div v-if="error" class="error-banner">{{ error }}</div>
    <div v-if="notice" class="notice-banner">{{ notice }}</div>

    <section class="obs-section">
      <h2>Break-Glass 内心材料审计查阅</h2>
      <p class="meta-line section-note">
        日记（diary）与悄悄话（whisper）默认不对日常界面暴露。提交理由后系统会先追加审计事件，再返回有限窗口记录。
      </p>
      <form class="obs-form" @submit.prevent="submitBreakGlass">
        <input
          v-model="bgReason"
          class="field-input"
          placeholder="必填：本次 Break-Glass 查阅原因"
          required
        />
        <div class="form-inline">
          <input v-model.number="bgLimit" type="number" min="1" max="50" class="field-input num-input" />
          <button type="submit" class="btn-primary" :disabled="bgLoading || !bgReason.trim()">
            {{ bgLoading ? '写入审计中...' : '记录审计并查阅' }}
          </button>
        </div>
      </form>

      <div v-if="bgAuditId" class="bg-results">
        <p class="meta-line">审计事件编号：{{ bgAuditId }}（共 {{ bgItems.length }} 条）</p>
        <ul class="bg-list">
          <li v-for="item in bgItems" :key="item.id" class="bg-item">
            <div class="meta-muted">
              {{ item.kind }} · {{ formatPrecisionTime(item.occurred_at, item.time_precision) }}
            </div>
            <p class="prose">{{ item.content }}</p>
          </li>
        </ul>
      </div>
    </section>

    <section class="obs-section">
      <h2>渠道身份绑定</h2>
      <form class="obs-form" @submit.prevent="submitBindAccount">
        <div class="form-grid">
          <select v-model="bindPersonId" class="field-select">
            <option v-for="p in people" :key="p.id" :value="p.id">
              {{ p.display_name || p.id }} ({{ p.id }})
            </option>
          </select>
          <input v-model="bindChannel" class="field-input" placeholder="渠道名（如 local / telegram）" required />
          <input v-model="bindExternalId" class="field-input" placeholder="外部账号 ID" required />
        </div>
        <label class="checkbox-row meta-line">
          <input v-model="bindVerified" type="checkbox" />
          <span>标记为已核验身份（仅已核验绑定可解析为对应人物）</span>
        </label>
        <div>
          <button type="submit" class="btn-secondary">保存绑定</button>
        </div>
      </form>

      <div v-if="accounts.length > 0" class="obs-table-wrap acct-table">
        <table class="obs-table">
          <thead>
            <tr>
              <th>渠道</th>
              <th>外部 ID</th>
              <th>核验状态</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="a in accounts" :key="a.id">
              <td>{{ a.channel }}</td>
              <td>{{ a.external_id }}</td>
              <td>{{ a.verified ? '已核验' : '未核验' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <section class="obs-section">
      <h2>SELF 故障回滚</h2>
      <p class="meta-line section-note">
        仅在 Growth 出现异常污染时使用，不应用于日常编辑她的人格。
      </p>
      <form class="obs-form" @submit.prevent="submitRollback">
        <div class="form-inline">
          <select v-model.number="rollbackVersion" class="field-select version-select">
            <option :value="0">v0（初始空白补充）</option>
            <option v-for="rev in selfRevisions" :key="rev.version" :value="rev.version">
              v{{ rev.version }} · {{ formatPrecisionTime(rev.created_at, 'day') }}
            </option>
          </select>
          <input
            v-model="rollbackReason"
            class="field-input"
            placeholder="必填：故障回滚原因"
            required
          />
          <button type="submit" class="btn-secondary" :disabled="rollingBack || !rollbackReason.trim()">
            {{ rollingBack ? '回滚中...' : '执行回滚' }}
          </button>
        </div>
      </form>
    </section>
  </div>
</template>

<style scoped>
.notice-banner {
  padding: 12px 16px;
  border-left: 2px solid var(--status-ok);
  background-color: var(--md-primary-container);
  color: var(--status-ok);
  font-size: var(--text-sm);
  margin-bottom: 20px;
}

.obs-section {
  padding-bottom: 36px;
  margin-bottom: 36px;
  border-bottom: 1px solid var(--obs-border);
}

.obs-section:last-child {
  border-bottom: none;
}

.obs-section h2 {
  margin-bottom: 10px;
}

.section-note {
  margin-bottom: 16px;
  max-width: 64ch;
}

.obs-form {
  display: grid;
  gap: 12px;
  max-width: 680px;
}

.form-inline {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
}

.form-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

.num-input {
  width: 96px;
}

.version-select {
  width: 220px;
}

.checkbox-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.bg-results {
  margin-top: 20px;
}

.bg-list {
  list-style: none;
  padding: 0;
  margin-top: 12px;
  display: grid;
  gap: 12px;
}

.bg-item {
  padding: 12px 14px;
  background-color: var(--obs-bg-elevated);
  border: 1px solid var(--obs-border);
  border-radius: var(--radius-sm);
}

.acct-table {
  margin-top: 18px;
  max-width: 680px;
}

@media (max-width: 767px) {
  .form-grid {
    grid-template-columns: 1fr;
  }
}
</style>
