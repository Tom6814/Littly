<script setup lang="ts">
import { useRoute } from 'vue-router'
import {
  BookOpen,
  Compass,
  Feather,
  KeyRound,
  MessageCircle,
  Moon,
  SlidersHorizontal,
  Sun,
  Terminal,
} from 'lucide-vue-next'
import { ownerToken, themeMode, toggleTheme, tokenDialogOpen } from '@/composables/useSession'

const route = useRoute()

const navItems = [
  { to: '/space', label: '此刻', icon: Compass, match: (p: string) => p === '/space' },
  { to: '/space/talk', label: '交谈', icon: MessageCircle, match: (p: string) => p.startsWith('/space/talk') },
  { to: '/space/chronicle', label: '记叙', icon: BookOpen, match: (p: string) => p.startsWith('/space/chronicle') },
  { to: '/space/self', label: '她自己', icon: Feather, match: (p: string) => p.startsWith('/space/self') },
]
</script>

<template>
  <div class="m3-shell">
    <!-- Desktop M3 Navigation Rail -->
    <aside class="m3-rail" aria-label="主导航">
      <RouterLink to="/" class="rail-brand" title="Littly">
        <span class="brand-mark" aria-hidden="true">
          <svg width="22" height="22" viewBox="0 0 24 24" fill="none">
            <circle cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2" opacity="0.35" />
            <circle cx="12" cy="12" r="4.5" fill="currentColor" />
          </svg>
        </span>
        <span class="brand-name">Littly</span>
      </RouterLink>

      <nav class="rail-nav">
        <RouterLink
          v-for="item in navItems"
          :key="item.to"
          :to="item.to"
          class="rail-item"
          :class="{ 'is-active': item.match(route.path) }"
        >
          <span class="rail-pill">
            <component :is="item.icon" :size="20" :stroke-width="item.match(route.path) ? 2.2 : 1.8" />
          </span>
          <span class="rail-label">{{ item.label }}</span>
        </RouterLink>
      </nav>

      <div class="rail-footer">
        <RouterLink to="/setup?step=profile" class="rail-util" title="设置">
          <SlidersHorizontal :size="18" />
        </RouterLink>
        <RouterLink to="/observatory" class="rail-util" title="观测台">
          <Terminal :size="18" />
        </RouterLink>
        <button
          type="button"
          class="rail-util"
          :class="{ 'has-token': Boolean(ownerToken) }"
          :title="ownerToken ? '已保存访问凭证' : '填写访问凭证'"
          aria-label="访问凭证"
          @click="tokenDialogOpen = true"
        >
          <KeyRound :size="18" />
        </button>
        <button
          type="button"
          class="rail-util"
          :title="themeMode === 'light' ? '切换深色' : '切换浅色'"
          aria-label="切换主题"
          @click="toggleTheme"
        >
          <Moon v-if="themeMode === 'light'" :size="18" />
          <Sun v-else :size="18" />
        </button>
      </div>
    </aside>

    <!-- Mobile Top Bar -->
    <header class="mobile-topbar">
      <RouterLink to="/" class="mobile-wordmark">
        <span class="mobile-dot" aria-hidden="true" />
        <span>Littly</span>
      </RouterLink>
      <div class="mobile-tools">
        <RouterLink to="/setup?step=profile" class="rail-util" aria-label="设置">
          <SlidersHorizontal :size="18" />
        </RouterLink>
        <RouterLink to="/observatory" class="rail-util" aria-label="观测台">
          <Terminal :size="18" />
        </RouterLink>
        <button
          type="button"
          class="rail-util"
          :class="{ 'has-token': Boolean(ownerToken) }"
          aria-label="访问凭证"
          @click="tokenDialogOpen = true"
        >
          <KeyRound :size="18" />
        </button>
        <button type="button" class="rail-util" aria-label="切换主题" @click="toggleTheme">
          <Moon v-if="themeMode === 'light'" :size="18" />
          <Sun v-else :size="18" />
        </button>
      </div>
    </header>

    <main class="m3-main">
      <RouterView />
    </main>

    <!-- Mobile M3 Navigation Bar -->
    <nav class="m3-bottom-bar" aria-label="移动端导航">
      <RouterLink
        v-for="item in navItems"
        :key="item.to"
        :to="item.to"
        class="bottom-item"
        :class="{ 'is-active': item.match(route.path) }"
      >
        <span class="bottom-pill">
          <component :is="item.icon" :size="19" :stroke-width="item.match(route.path) ? 2.2 : 1.8" />
        </span>
        <span class="bottom-label">{{ item.label }}</span>
      </RouterLink>
    </nav>
  </div>
</template>

<style scoped>
.m3-shell {
  min-height: 100dvh;
  display: flex;
  background-color: var(--md-surface);
}

/* Desktop Navigation Rail */
.m3-rail {
  position: sticky;
  top: 0;
  height: 100dvh;
  width: var(--rail-width);
  flex-shrink: 0;
  background-color: var(--md-surface-low);
  border-right: 1px solid var(--md-outline-variant);
  padding: 20px 10px 22px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: space-between;
  z-index: 30;
}

.rail-brand {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  color: var(--md-primary);
}

.brand-mark {
  width: 44px;
  height: 44px;
  border-radius: 16px;
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
  box-shadow: var(--glisse-rim);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.brand-name {
  font-size: var(--text-sm);
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--md-on-surface);
}

.rail-nav {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 14px;
  width: 100%;
}

.rail-item {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  width: 100%;
  color: var(--md-on-surface-variant);
}

.rail-pill {
  width: 56px;
  height: 32px;
  border-radius: var(--radius-pill);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transition: background-color var(--dur-med) var(--ease-emphasized),
    color var(--dur-med) var(--ease-emphasized);
}

.rail-item:hover .rail-pill {
  background-color: var(--glisse-state-hover);
  color: var(--md-on-surface);
}

.rail-item.is-active .rail-pill {
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
  box-shadow: var(--glisse-rim);
}

.rail-label {
  font-size: var(--text-sm);
  font-weight: 500;
}

.rail-item.is-active .rail-label {
  color: var(--md-on-surface);
  font-weight: 600;
}

.rail-footer {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
}

.rail-util {
  width: 40px;
  height: 40px;
  border-radius: var(--radius-pill);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--md-on-surface-variant);
  transition: background-color var(--dur-fast) var(--ease-emphasized),
    color var(--dur-fast) var(--ease-emphasized);
}

.rail-util:hover {
  background-color: var(--glisse-state-hover);
  color: var(--md-on-surface);
}

.rail-util.has-token {
  background-color: var(--md-secondary-container);
  color: var(--md-on-secondary-container);
}

.m3-main {
  flex: 1;
  min-width: 0;
}

.mobile-topbar,
.m3-bottom-bar {
  display: none;
}

@media (max-width: 767px) {
  .m3-shell {
    flex-direction: column;
  }

  .m3-rail {
    display: none;
  }

  .mobile-topbar {
    position: sticky;
    top: 0;
    z-index: 30;
    height: 58px;
    padding: 0 16px;
    background-color: var(--md-surface);
    border-bottom: 1px solid var(--md-outline-variant);
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .mobile-wordmark {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: var(--text-wordmark);
    font-weight: 700;
    letter-spacing: -0.025em;
    color: var(--md-on-surface);
  }

  .mobile-dot {
    width: 10px;
    height: 10px;
    border-radius: var(--radius-pill);
    background-color: var(--md-primary);
  }

  .mobile-tools {
    display: flex;
    align-items: center;
    gap: 4px;
  }

  .m3-bottom-bar {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 35;
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    background-color: var(--md-surface-low);
    border-top: 1px solid var(--md-outline-variant);
    padding: 8px 6px calc(8px + env(safe-area-inset-bottom, 0px));
  }

  .bottom-item {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    color: var(--md-on-surface-variant);
  }

  .bottom-pill {
    width: 56px;
    height: 30px;
    border-radius: var(--radius-pill);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    transition: background-color var(--dur-med) var(--ease-emphasized);
  }

  .bottom-item.is-active .bottom-pill {
    background-color: var(--md-primary-container);
    color: var(--md-on-primary-container);
  }

  .bottom-label {
    font-size: var(--text-sm);
    font-weight: 500;
  }

  .bottom-item.is-active .bottom-label {
    color: var(--md-on-surface);
    font-weight: 600;
  }
}
</style>
