<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { BookMarked, Brain, Plus, Search, Users } from 'lucide-vue-next'
import { api, ApiError } from '@/api/client'
import type { KnowledgeItem, MemoryItem, Person, RelationshipAssessment } from '@/api/types'
import { authVersion, openEvidence, tokenDialogOpen } from '@/composables/useSession'
import { formatCertaintyLabel, formatPrecisionTime, isZeroTime } from '@/composables/useTimeFormat'

const activeTab = ref<'memory' | 'people'>('memory')
const loading = ref(true)
const needsAuth = ref(false)
const errorMsg = ref('')

const searchQuery = ref('')
const memories = ref<MemoryItem[]>([])
const knowledge = ref<KnowledgeItem[]>([])

const people = ref<Person[]>([])
const selectedPerson = ref<Person | null>(null)
const assessments = ref<RelationshipAssessment[]>([])
const loadingAssessments = ref(false)

const showAddPerson = ref(false)
const newPerson = ref({
  id: '',
  display_name: '',
  nickname: '',
  relationship: '',
  tier: 'familiar',
  brief: '',
})
const savingPerson = ref(false)

async function loadMemoriesAndKnowledge() {
  loading.value = true
  errorMsg.value = ''
  needsAuth.value = false
  try {
    const [mRes, kRes] = await Promise.all([
      api.memories(searchQuery.value.trim(), 40),
      api.knowledge(searchQuery.value.trim(), 30),
    ])
    memories.value = mRes
    knowledge.value = kRes
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      needsAuth.value = true
    } else {
      errorMsg.value = e instanceof Error ? e.message : '读取记忆与所读失败'
    }
  } finally {
    loading.value = false
  }
}

async function loadPeople() {
  loading.value = true
  errorMsg.value = ''
  needsAuth.value = false
  try {
    people.value = await api.people()
    if (people.value.length && !selectedPerson.value) {
      await selectPerson(people.value[0])
    }
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      needsAuth.value = true
    } else {
      errorMsg.value = e instanceof Error ? e.message : '读取人物关系失败'
    }
  } finally {
    loading.value = false
  }
}

async function selectPerson(person: Person) {
  selectedPerson.value = person
  loadingAssessments.value = true
  try {
    assessments.value = await api.relationships(person.id)
  } catch {
    assessments.value = []
  } finally {
    loadingAssessments.value = false
  }
}

async function createPerson() {
  if (!newPerson.value.id.trim() || !newPerson.value.display_name.trim()) return
  savingPerson.value = true
  errorMsg.value = ''
  try {
    await api.putPerson({
      id: newPerson.value.id.trim(),
      display_name: newPerson.value.display_name.trim(),
      nickname: newPerson.value.nickname.trim(),
      relationship: newPerson.value.relationship.trim(),
      tier: newPerson.value.tier,
      brief: newPerson.value.brief.trim(),
    })
    newPerson.value = { id: '', display_name: '', nickname: '', relationship: '', tier: 'familiar', brief: '' }
    showAddPerson.value = false
    await loadPeople()
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '添加人物失败'
  } finally {
    savingPerson.value = false
  }
}

function memoryTimeText(m: MemoryItem): string {
  if (m.source_occurred_from && !isZeroTime(m.source_occurred_from)) {
    return `发生于 ${formatPrecisionTime(m.source_occurred_from)}`
  }
  return `整理于 ${formatPrecisionTime(m.created_at)}`
}

watch(activeTab, (tab) => {
  if (tab === 'memory') loadMemoriesAndKnowledge()
  else loadPeople()
})

onMounted(loadMemoriesAndKnowledge)
watch(authVersion, () => {
  if (activeTab.value === 'memory') loadMemoriesAndKnowledge()
  else loadPeople()
})
</script>

<template>
  <div class="page-container">
    <header class="page-header chronicle-head">
      <div>
        <h1>记叙与人</h1>
        <p class="page-subtitle">个人经历记忆、外部阅读知识与关系演化严格分栏，保留证据出处与不确定性。</p>
      </div>

      <div class="segmented" role="tablist" aria-label="记叙视图">
        <button
          type="button"
          role="tab"
          class="segmented-item"
          :aria-selected="activeTab === 'memory'"
          @click="activeTab = 'memory'"
        >
          记忆与所读
        </button>
        <button
          type="button"
          role="tab"
          class="segmented-item"
          :aria-selected="activeTab === 'people'"
          @click="activeTab = 'people'"
        >
          关系
        </button>
      </div>
    </header>

    <div v-if="needsAuth" class="m3-card auth-card">
      <h2>需要访问凭证</h2>
      <p class="prose">当前实例开启了 Owner 令牌校验，配置后即可查看记叙与关系。</p>
      <button type="button" class="btn-primary" @click="tokenDialogOpen = true">配置访问凭证</button>
    </div>

    <div v-else-if="errorMsg" class="error-banner">{{ errorMsg }}</div>

    <!-- Memory & Knowledge View -->
    <template v-else-if="activeTab === 'memory'">
      <form class="search-bar" @submit.prevent="loadMemoriesAndKnowledge">
        <div class="search-input-wrap">
          <Search :size="17" class="search-icon" />
          <input
            v-model="searchQuery"
            type="search"
            class="field-input search-field"
            placeholder="按关键词检索个人记忆与外部阅读…"
          />
        </div>
        <button type="submit" class="btn-primary">检索</button>
      </form>

      <div class="chronicle-grid">
        <section class="m3-card">
          <div class="card-header">
            <div class="card-title-group">
              <span class="card-icon"><Brain :size="17" /></span>
              <h2>个人记忆</h2>
            </div>
            <span class="meta-muted">{{ memories.length }} 条</span>
          </div>

          <p v-if="loading" class="meta-line">加载中…</p>
          <p v-else-if="!memories.length" class="empty-note">
            当前受众范围内还没有沉淀出个人记忆。随着日常交谈与 Dream 整理，她的经历会自然汇聚在这里。
          </p>
          <ul v-else class="item-list">
            <li
              v-for="m in memories"
              :key="m.id"
              class="memory-entry"
              :class="{ 'quote-uncertain': m.uncertain }"
            >
              <p class="prose">{{ m.text }}</p>
              <div class="entry-meta">
                <span class="meta-line">{{ memoryTimeText(m) }}</span>
                <span v-if="m.uncertain" class="meta-line status-text-warn">· 不确定推断</span>
                <span v-if="m.recall_count" class="meta-muted">· 回忆 {{ m.recall_count }} 次</span>
                <button
                  v-for="evId in (m.source_event_ids || []).slice(0, 3)"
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
              <span class="card-icon"><BookMarked :size="17" /></span>
              <h2>外部所读</h2>
            </div>
            <span class="meta-muted">{{ knowledge.length }} 条</span>
          </div>

          <p v-if="loading" class="meta-line">加载中…</p>
          <p v-else-if="!knowledge.length" class="empty-note">
            还没有导入外部阅读资料。可以在观测台的「知识与工作台」中为她导入带文档出处的内容。
          </p>
          <ul v-else class="item-list">
            <li v-for="k in knowledge" :key="k.id" class="knowledge-card">
              <h3>{{ k.title || k.document_id }}</h3>
              <p class="prose">{{ k.text }}</p>
              <p class="meta-muted">
                出处 {{ k.document_id }}<span v-if="k.span"> / {{ k.span }}</span>
                <span v-if="k.origin"> · {{ k.origin }}</span>
              </p>
            </li>
          </ul>
        </section>
      </div>
    </template>

    <!-- People & Relationships View -->
    <template v-else>
      <div class="people-grid">
        <section class="m3-card">
          <div class="card-header">
            <div class="card-title-group">
              <span class="card-icon"><Users :size="17" /></span>
              <h2>她认识的人</h2>
            </div>
            <button type="button" class="btn-secondary" @click="showAddPerson = !showAddPerson">
              <Plus :size="15" />
              <span>新增</span>
            </button>
          </div>

          <form v-if="showAddPerson" class="add-person-form" @submit.prevent="createPerson">
            <input v-model="newPerson.id" class="field-input" placeholder="唯一 ID（如 owner）" required />
            <input v-model="newPerson.display_name" class="field-input" placeholder="称呼" required />
            <input v-model="newPerson.relationship" class="field-input" placeholder="关系（如 同行者）" />
            <input v-model="newPerson.brief" class="field-input" placeholder="简短备注" />
            <button type="submit" class="btn-primary" :disabled="savingPerson">
              {{ savingPerson ? '保存中…' : '保存人物' }}
            </button>
          </form>

          <p v-if="loading" class="meta-line">加载中…</p>
          <p v-else-if="!people.length" class="empty-note">还没有登记认识的人。</p>
          <ul v-else class="person-list">
            <li v-for="p in people" :key="p.id">
              <button
                type="button"
                class="person-row"
                :class="{ 'is-active': selectedPerson?.id === p.id }"
                @click="selectPerson(p)"
              >
                <div class="person-avatar">{{ (p.display_name || p.id).slice(0, 1).toUpperCase() }}</div>
                <div class="person-info">
                  <h3>{{ p.display_name || p.id }}</h3>
                  <p class="meta-line">{{ p.relationship || p.tier || '熟人' }}</p>
                </div>
              </button>
            </li>
          </ul>
        </section>

        <section class="m3-card-tonal">
          <div class="card-header">
            <h2>{{ selectedPerson ? `${selectedPerson.display_name || selectedPerson.id} · 关系演化` : '关系演化' }}</h2>
          </div>

          <p v-if="!selectedPerson" class="empty-note">从左侧选择一位人物，查看她基于证据形成的关系判断。</p>
          <template v-else>
            <p v-if="selectedPerson.brief" class="prose person-brief">{{ selectedPerson.brief }}</p>
            <p v-if="loadingAssessments" class="meta-line">读取关系记录…</p>
            <p v-else-if="!assessments.length" class="empty-note">
              还没有针对 {{ selectedPerson.display_name || selectedPerson.id }} 的关系评估记录。
            </p>
            <ul v-else class="item-list">
              <li
                v-for="a in assessments"
                :key="a.id"
                class="knowledge-card"
                :class="{ 'quote-uncertain': a.certainty !== 'confirmed' }"
              >
                <div class="entry-meta">
                  <span
                    class="meta-line"
                    :class="a.certainty === 'confirmed' ? 'status-text-ok' : 'status-text-warn'"
                  >
                    {{ formatCertaintyLabel(a.certainty) }}
                  </span>
                  <span class="meta-muted">· {{ formatPrecisionTime(a.created_at) }}</span>
                </div>
                <p class="prose">{{ a.summary }}</p>
                <p v-if="a.confirmation_question" class="meta-line status-text-warn">
                  待确认问题：{{ a.confirmation_question }}
                </p>
                <div v-if="a.source_event_ids?.length" class="entry-meta">
                  <button
                    v-for="evId in a.source_event_ids.slice(0, 3)"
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
          </template>
        </section>
      </div>
    </template>
  </div>
</template>

<style scoped>
.chronicle-head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 16px;
  flex-wrap: wrap;
}

.auth-card {
  display: grid;
  gap: 14px;
  justify-items: start;
}

.search-bar {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 22px;
  max-width: 620px;
}

.search-input-wrap {
  position: relative;
  flex: 1;
}

.search-icon {
  position: absolute;
  left: 14px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--md-outline);
  pointer-events: none;
}

.search-field {
  padding-left: 40px;
  border-radius: var(--radius-pill);
}

.chronicle-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.15fr) minmax(0, 1fr);
  gap: 20px;
  align-items: start;
}

.people-grid {
  display: grid;
  grid-template-columns: minmax(260px, 0.85fr) minmax(0, 1.35fr);
  gap: 20px;
  align-items: start;
}

.item-list,
.person-list {
  list-style: none;
  padding: 0;
  display: grid;
  gap: 14px;
}

.memory-entry {
  padding: 16px 18px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-low);
  display: grid;
  gap: 8px;
}

.knowledge-card {
  padding: 16px 18px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-lowest);
  border: 1px solid var(--md-outline-variant);
  display: grid;
  gap: 6px;
}

.entry-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.add-person-form {
  display: grid;
  gap: 10px;
  margin-bottom: 18px;
  padding: 16px;
  border-radius: var(--radius-md);
  background-color: var(--md-surface-low);
}

.person-row {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 14px;
  border-radius: var(--radius-md);
  text-align: left;
  transition: background-color var(--dur-fast) var(--ease-emphasized);
}

.person-row:hover {
  background-color: var(--md-surface-low);
}

.person-row.is-active {
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
}

.person-avatar {
  width: 38px;
  height: 38px;
  border-radius: var(--radius-pill);
  background-color: var(--md-secondary-container);
  color: var(--md-on-secondary-container);
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.person-brief {
  margin-bottom: 16px;
}

@media (max-width: 860px) {
  .chronicle-grid,
  .people-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
