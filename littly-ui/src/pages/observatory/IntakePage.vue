<script setup lang="ts">
import { ref } from 'vue'
import { api } from '@/api/client'

const error = ref('')
const notice = ref('')

const knowForm = ref({
  title: '',
  document_id: '',
  span: '',
  origin: 'manual_import',
  audience_scope: 'agent_public',
  text: '',
})
const savingKnow = ref(false)

const wsForm = ref({
  kind: 'note',
  title: '',
  content: '',
})
const savingWs = ref(false)

async function submitKnowledge() {
  if (!knowForm.value.document_id.trim() || !knowForm.value.span.trim() || !knowForm.value.text.trim()) return
  savingKnow.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.putKnowledge({
      title: knowForm.value.title.trim(),
      document_id: knowForm.value.document_id.trim(),
      span: knowForm.value.span.trim(),
      origin: knowForm.value.origin.trim() || 'manual_import',
      audience_scope: knowForm.value.audience_scope,
      text: knowForm.value.text.trim(),
    })
    knowForm.value.title = ''
    knowForm.value.document_id = ''
    knowForm.value.span = ''
    knowForm.value.text = ''
    notice.value = '外部知识条目已写入投影存储，可在「记叙与人」中检索。'
  } catch (err) {
    error.value = err instanceof Error ? err.message : '导入外部知识失败'
  } finally {
    savingKnow.value = false
  }
}

async function submitWorkspace() {
  if (!wsForm.value.title.trim() || !wsForm.value.content.trim()) return
  savingWs.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.putWorkspace({
      kind: wsForm.value.kind,
      title: wsForm.value.title.trim(),
      body: wsForm.value.content.trim(),
    })
    wsForm.value.title = ''
    wsForm.value.content = ''
    notice.value = '案头工作面条目已保存。'
  } catch (err) {
    const raw = err instanceof Error ? err.message : ''
    error.value = raw.includes('workspace item title and body are required')
      ? '案头标题和正文都必须填写；请补充后再保存。'
      : raw || '保存案头笔记失败'
  } finally {
    savingWs.value = false
  }
}
</script>

<template>
  <div class="page-container">
    <header class="page-header">
      <h1>知识导入与案头工作台</h1>
      <p class="page-subtitle">
        外部资料必须附带文档标识与片段位置（DocumentID / Span），与她的亲身记忆严格区分。
      </p>
    </header>

    <div v-if="error" class="error-banner">{{ error }}</div>
    <div v-if="notice" class="notice-banner">{{ notice }}</div>

    <div class="intake-grid">
      <section class="intake-col">
        <h2>导入外部阅读知识</h2>
        <form class="obs-form" @submit.prevent="submitKnowledge">
          <input v-model="knowForm.title" class="field-input" placeholder="标题（可选）" />
          <div class="two-col">
            <input v-model="knowForm.document_id" class="field-input" placeholder="必填：文档标识 (DocumentID)" required />
            <input v-model="knowForm.span" class="field-input" placeholder="必填：章节/页码 (Span)" required />
          </div>
          <select v-model="knowForm.audience_scope" class="field-select">
            <option value="agent_public">公开可见 (agent_public)</option>
            <option value="dyad_private">双方私密 (dyad_private)</option>
          </select>
          <textarea
            v-model="knowForm.text"
            class="field-textarea"
            placeholder="必填：知识正文"
            required
          />
          <div>
            <button type="submit" class="btn-primary" :disabled="savingKnow">
              {{ savingKnow ? '写入中...' : '写入外部知识' }}
            </button>
          </div>
        </form>
      </section>

      <section class="intake-col">
        <h2>添加案头工作面条目</h2>
        <form class="obs-form" @submit.prevent="submitWorkspace">
          <div class="two-col">
            <select v-model="wsForm.kind" class="field-select">
              <option value="note">笔记 (note)</option>
              <option value="draft">草稿 (draft)</option>
            </select>
            <input v-model="wsForm.title" class="field-input" placeholder="必填：标题" required />
          </div>
          <textarea
            v-model="wsForm.content"
            class="field-textarea"
            placeholder="必填：案头内容"
            required
          />
          <div>
            <button type="submit" class="btn-secondary" :disabled="savingWs">
              {{ savingWs ? '保存中...' : '保存到案头' }}
            </button>
          </div>
        </form>
      </section>
    </div>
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

.intake-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 48px;
  align-items: start;
}

.intake-col h2 {
  margin-bottom: 16px;
}

.obs-form {
  display: grid;
  gap: 12px;
}

.two-col {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

@media (max-width: 900px) {
  .intake-grid,
  .two-col {
    grid-template-columns: 1fr;
  }
}
</style>
