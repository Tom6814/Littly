<script setup lang="ts">
import { useRoute } from 'vue-router'
import { ArrowLeft, KeyRound, Moon, Sun } from 'lucide-vue-next'
import { ownerToken, themeMode, toggleTheme, tokenDialogOpen } from '@/composables/useSession'

const route = useRoute()

const obsItems = [
  { to: '/observatory', label: '运行概览', exact: true },
  { to: '/observatory/traces', label: '推理回放', exact: false },
  { to: '/observatory/acp', label: 'ACP 契约', exact: false },
  { to: '/observatory/boundary', label: '边界与审计', exact: false },
  { to: '/observatory/intake', label: '知识与工作台', exact: false },
]

function isActive(to: string, exact: boolean) {
  return exact ? route.path === to : route.path.startsWith(to)
}
</script>

<template>
  <div class="obs-shell">
    <header class="obs-header">
      <div class="obs-header-inner">
        <div class="obs-brand">
          <RouterLink to="/space/settings?section=runtime" class="back-pill">
            <ArrowLeft :size="15" />
            <span>设置</span>
          </RouterLink>
          <span class="obs-title">观测台</span>
        </div>

        <nav class="obs-nav" aria-label="观测台导航">
          <RouterLink
            v-for="item in obsItems"
            :key="item.to"
            :to="item.to"
            class="obs-pill"
            :class="{ 'is-active': isActive(item.to, item.exact) }"
          >
            {{ item.label }}
          </RouterLink>
        </nav>

        <div class="obs-tools">
          <button
            type="button"
            class="obs-icon-btn"
            :class="{ 'has-token': Boolean(ownerToken) }"
            aria-label="访问凭证"
            @click="tokenDialogOpen = true"
          >
            <KeyRound :size="17" />
          </button>
          <button
            type="button"
            class="obs-icon-btn"
            aria-label="切换主题"
            @click="toggleTheme"
          >
            <Moon v-if="themeMode === 'light'" :size="17" />
            <Sun v-else :size="17" />
          </button>
        </div>
      </div>
    </header>

    <main class="obs-main">
      <RouterView />
    </main>
  </div>
</template>

<style scoped>
.obs-shell {
  min-height: 100dvh;
  background-color: var(--obs-surface);
  color: var(--md-on-surface);
  display: flex;
  flex-direction: column;
}

.obs-header {
  position: sticky;
  top: 0;
  z-index: 30;
  background-color: var(--obs-surface);
  border-bottom: 1px solid var(--obs-outline);
}

.obs-header-inner {
  max-width: var(--max-width);
  margin: 0 auto;
  padding: 12px 32px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
  flex-wrap: wrap;
}

.obs-brand {
  display: flex;
  align-items: center;
  gap: 12px;
}

.back-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 14px;
  border-radius: var(--radius-pill);
  background-color: var(--obs-surface-low);
  color: var(--md-on-surface-variant);
  font-size: var(--text-sm);
  font-weight: 500;
  transition: background-color var(--dur-fast) var(--ease-emphasized), color var(--dur-fast) var(--ease-emphasized);
}

.back-pill:hover {
  background-color: var(--md-secondary-container);
  color: var(--md-on-secondary-container);
}

.obs-title {
  font-size: var(--text-body);
  font-weight: 700;
  color: var(--md-on-surface);
}

.obs-nav {
  display: flex;
  align-items: center;
  gap: 6px;
  overflow-x: auto;
}

.obs-pill {
  font-size: var(--text-sm);
  font-weight: 500;
  color: var(--md-on-surface-variant);
  padding: 7px 14px;
  border-radius: var(--radius-pill);
  white-space: nowrap;
  transition: background-color var(--dur-fast) var(--ease-emphasized), color var(--dur-fast) var(--ease-emphasized);
}

.obs-pill:hover {
  background-color: var(--obs-surface-low);
  color: var(--md-on-surface);
}

.obs-pill.is-active {
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
  font-weight: 600;
}

.obs-tools {
  display: flex;
  align-items: center;
  gap: 6px;
}

.obs-icon-btn {
  width: 36px;
  height: 36px;
  border-radius: var(--radius-pill);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--md-on-surface-variant);
  transition: background-color var(--dur-fast) var(--ease-emphasized);
}

.obs-icon-btn:hover {
  background-color: var(--obs-surface-low);
  color: var(--md-on-surface);
}

.obs-icon-btn.has-token {
  background-color: var(--md-secondary-container);
  color: var(--md-on-secondary-container);
}

.obs-main {
  flex: 1;
}

@media (max-width: 767px) {
  .obs-header-inner {
    padding: 10px 16px;
  }

  .obs-nav {
    order: 3;
    width: 100%;
  }
}
</style>
