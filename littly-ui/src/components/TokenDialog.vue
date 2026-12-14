<script setup lang="ts">
import { ref, watch } from 'vue'
import { X } from 'lucide-vue-next'
import { ownerToken, saveOwnerToken, tokenDialogOpen } from '@/composables/useSession'

const draft = ref('')

watch(tokenDialogOpen, (open) => {
  if (open) {
    draft.value = ownerToken.value
  }
})

function handleSubmit() {
  saveOwnerToken(draft.value)
}

function handleClear() {
  draft.value = ''
  saveOwnerToken('')
}
</script>

<template>
  <Teleport to="body">
    <div v-if="tokenDialogOpen" class="dialog-backdrop" @click.self="tokenDialogOpen = false">
      <div class="dialog-card" role="dialog" aria-label="Owner 认证令牌">
        <div class="dialog-header">
          <h2>访问凭证</h2>
          <button
            type="button"
            class="icon-close"
            aria-label="关闭"
            @click="tokenDialogOpen = false"
          >
            <X :size="18" />
          </button>
        </div>

        <form class="dialog-body" @submit.prevent="handleSubmit">
          <p class="meta-line">
            访问日常接口、观测台推理链与 Break-Glass 需要 Owner Bearer 令牌。请粘贴初始化完成时一次性显示的凭证；如果你显式使用 <code>LITTLY_V3_OWNER_TOKEN</code> 启动，也可以填写该值。令牌仅保存在当前标签页的 sessionStorage 中。
          </p>
          <label class="field-label" for="owner-token-input">Owner Bearer Token</label>
          <input
            id="owner-token-input"
            v-model="draft"
            type="password"
            class="field-input"
            placeholder="输入运行时配置的 owner token"
            autocomplete="off"
          />
          <div class="dialog-actions">
            <button v-if="ownerToken" type="button" class="btn-secondary" @click="handleClear">
              清除令牌
            </button>
            <button type="submit" class="btn-primary">保存凭证</button>
          </div>
        </form>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.dialog-backdrop {
  position: fixed;
  inset: 0;
  z-index: 70;
  background-color: var(--backdrop-scrim);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.dialog-card {
  width: min(440px, 100%);
  background-color: var(--md-surface-lowest);
  border: 1px solid var(--md-outline-variant);
  border-radius: var(--radius-xl);
  box-shadow: var(--glisse-shadow-md), var(--glisse-rim);
}

.dialog-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 20px 24px;
  border-bottom: 1px solid var(--md-outline-variant);
}

.icon-close {
  width: 34px;
  height: 34px;
  border-radius: var(--radius-pill);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--md-on-surface-variant);
  transition: background-color var(--dur-fast) var(--ease-emphasized);
}

.icon-close:hover {
  background-color: var(--md-surface-container);
  color: var(--md-on-surface);
}

.dialog-body {
  padding: 22px 24px 24px;
  display: grid;
  gap: 14px;
}

.field-label {
  font-size: var(--text-sm);
  font-weight: 600;
  color: var(--md-on-surface);
}

.dialog-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 6px;
}
</style>
