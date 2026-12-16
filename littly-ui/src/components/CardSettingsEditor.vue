<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ImagePlus, Loader2, Plus, Trash2 } from 'lucide-vue-next'
import { api } from '@/api/client'
import type { CardContactMethod, PersonalCard } from '@/api/types'

const emit = defineEmits<{
  saved: []
  error: [message: string]
}>()

const loading = ref(true)
const saving = ref(false)
const uploadingAvatar = ref(false)
const settings = ref<PersonalCard | null>(null)
const contacts = ref<CardContactMethod[]>([])

async function load() {
  loading.value = true
  try {
    const loaded = await api.cardSettings()
    settings.value = loaded
    contacts.value = (loaded.contacts || []).map((contact) => ({ ...contact }))
  } catch (e) {
    emit('error', e instanceof Error ? e.message : '名片设置读取失败')
  } finally {
    loading.value = false
  }
}

function channelLabel(channel: string): string {
  if (channel === 'wechat') return '微信'
  if (channel === 'qq') return 'QQ'
  if (channel === 'email') return '邮箱'
  if (channel === 'web') return '网页'
  return channel
}

function addContact(channel = 'wechat') {
  contacts.value.push({
    id: '', channel, label: channelLabel(channel), account: '', qr_text: '', visible: false,
  })
}

function removeContact(index: number) {
  contacts.value.splice(index, 1)
}

function normalizeChannel(index: number) {
  const contact = contacts.value[index]
  contact.channel = contact.channel.trim().toLowerCase()
  if (!contact.label) contact.label = channelLabel(contact.channel)
}

async function saveContacts(): Promise<boolean> {
  if (saving.value) return false
  saving.value = true
  try {
    const saved = await api.saveCardSettings(contacts.value.map((contact) => ({
      ...contact,
      channel: contact.channel.trim().toLowerCase(),
      label: contact.label?.trim() || '',
      account: contact.account?.trim() || '',
      qr_text: contact.qr_text?.trim() || '',
    })))
    settings.value = saved
    contacts.value = (saved.contacts || []).map((contact) => ({ ...contact }))
    emit('saved')
    return true
  } catch (e) {
    emit('error', e instanceof Error ? e.message : '联系方式保存失败')
    return false
  } finally {
    saving.value = false
  }
}

defineExpose({ saveContacts })

async function chooseAvatar(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || uploadingAvatar.value) return
  if (!['image/png', 'image/jpeg', 'image/webp'].includes(file.type)) {
    emit('error', '头像可以使用 PNG、JPG 或 WebP。')
    return
  }
  if (file.size > 2 * 1024 * 1024) {
    emit('error', '头像需要小于 2 MiB。')
    return
  }
  uploadingAvatar.value = true
  try {
    settings.value = await api.uploadCardAvatar(file)
    emit('saved')
  } catch (e) {
    emit('error', e instanceof Error ? e.message : '头像上传失败')
  } finally {
    uploadingAvatar.value = false
  }
}

async function removeAvatar() {
  if (uploadingAvatar.value) return
  uploadingAvatar.value = true
  try {
    settings.value = await api.deleteCardAvatar()
    emit('saved')
  } catch (e) {
    emit('error', e instanceof Error ? e.message : '头像删除失败')
  } finally {
    uploadingAvatar.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="card-editor">
    <div v-if="loading" class="editor-loading">
      <Loader2 :size="17" class="spin" />
      正在读取名片设置…
    </div>
    <template v-else>
      <section class="avatar-block" aria-label="头像">
        <div class="avatar-preview">
          <img v-if="settings?.avatar_url" :src="settings.avatar_url" alt="她的头像" />
          <span v-else>{{ (settings?.name || 'L').slice(0, 1) }}</span>
        </div>
        <div class="avatar-actions">
          <label class="avatar-upload">
            <input type="file" accept="image/png,image/jpeg,image/webp" @change="chooseAvatar" />
            <Loader2 v-if="uploadingAvatar" :size="15" class="spin" />
            <ImagePlus v-else :size="15" />
            {{ settings?.avatar_url ? '更换头像' : '设置头像' }}
          </label>
          <button v-if="settings?.avatar_url" type="button" class="text-action" :disabled="uploadingAvatar" @click="removeAvatar">
            移除
          </button>
        </div>
      </section>

      <section class="contact-block" aria-label="联系方式">
        <div class="contact-head">
          <h3>联系方式</h3>
          <div class="quick-add">
            <button type="button" @click="addContact('wechat')"><Plus :size="14" />微信</button>
            <button type="button" @click="addContact('qq')"><Plus :size="14" />QQ</button>
            <button type="button" @click="addContact('')"><Plus :size="14" />其他</button>
          </div>
        </div>
        <p v-if="contacts.length === 0" class="empty-line">暂时还没有联系方式。</p>
        <article v-for="(contact, index) in contacts" :key="index" class="contact-row">
          <div class="contact-grid">
            <label>
              <span>渠道</span>
              <input v-model="contact.channel" type="text" placeholder="wechat" @blur="normalizeChannel(index)" />
            </label>
            <label>
              <span>显示名称</span>
              <input v-model="contact.label" type="text" placeholder="微信" />
            </label>
            <label>
              <span>账户名</span>
              <input v-model="contact.account" type="text" placeholder="账号或用户名" />
            </label>
            <label>
              <span>二维码链接或文字（可选）</span>
              <input v-model="contact.qr_text" type="text" placeholder="二维码指向的链接或文字" />
            </label>
          </div>
          <div class="contact-actions">
            <label class="visible-toggle">
              <input v-model="contact.visible" type="checkbox" />
              <span>在名片上显示</span>
            </label>
            <button type="button" class="icon-action" aria-label="删除联系方式" @click="removeContact(index)">
              <Trash2 :size="15" />
            </button>
          </div>
        </article>
        <div class="save-row">
          <button type="button" class="save-button" :disabled="saving" @click="saveContacts">
            <Loader2 v-if="saving" :size="15" class="spin" />
            {{ saving ? '正在保存…' : '保存联系方式' }}
          </button>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.card-editor {
  display: grid;
  gap: 22px;
}

.editor-loading,
.empty-line {
  color: var(--md-on-surface-variant);
  font-size: var(--text-sm);
}

.editor-loading {
  display: flex;
  align-items: center;
  gap: 8px;
}

.avatar-block {
  display: flex;
  align-items: center;
  gap: 16px;
}

.avatar-preview {
  width: 76px;
  height: 76px;
  border-radius: 26px;
  overflow: hidden;
  display: grid;
  place-items: center;
  background: var(--md-primary-container);
  color: var(--md-on-primary-container);
  font-size: 1.8rem;
  font-weight: 650;
}

.avatar-preview img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.avatar-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.avatar-upload,
.save-button,
.quick-add button {
  border: 1px solid var(--md-outline-variant);
  border-radius: var(--radius-pill);
  color: var(--md-on-surface);
  background: transparent;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
}

.avatar-upload {
  padding: 9px 14px;
}

.avatar-upload input {
  display: none;
}

.text-action,
.icon-action {
  border: 0;
  background: transparent;
  color: var(--md-on-surface-variant);
  cursor: pointer;
}

.contact-block {
  display: grid;
  gap: 14px;
}

.contact-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.contact-head h3 {
  margin: 0;
  font-size: var(--text-base);
}

.quick-add {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

.quick-add button {
  padding: 6px 10px;
  font-size: var(--text-sm);
}

.contact-row {
  border: 1px solid var(--md-outline-variant);
  border-radius: var(--radius-lg);
  padding: 14px;
  display: grid;
  gap: 12px;
}

.contact-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.contact-grid label {
  display: grid;
  gap: 6px;
}

.contact-grid span {
  color: var(--md-on-surface-variant);
  font-size: var(--text-xs);
}

.contact-grid input {
  border: 1px solid var(--md-outline-variant);
  border-radius: var(--radius-md);
  padding: 9px 10px;
  background: transparent;
  color: var(--md-on-surface);
}

.contact-actions {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.visible-toggle {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--md-on-surface-variant);
  font-size: var(--text-sm);
}

.save-row {
  display: flex;
  justify-content: flex-end;
}

.save-button {
  padding: 9px 15px;
}

.spin {
  animation: spin 0.9s linear infinite;
}

@keyframes spin {
  to { transform: rotate(360deg); }
}

@media (max-width: 680px) {
  .contact-grid {
    grid-template-columns: 1fr;
  }
  .contact-head {
    align-items: flex-start;
    flex-direction: column;
  }
}
</style>
