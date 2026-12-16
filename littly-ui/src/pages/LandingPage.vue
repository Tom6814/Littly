<script setup lang="ts">
import { ArrowRight } from 'lucide-vue-next'
</script>

<template>
  <main class="landing-page">
    <div class="landing-center">
      <RouterLink to="/space" class="landing-mark" aria-label="进入 Littly">
        <svg viewBox="0 0 220 220" fill="none" aria-hidden="true">
          <circle cx="110" cy="110" r="96" stroke="currentColor" stroke-opacity="0.12" stroke-width="1.5" />
          <circle cx="110" cy="110" r="68" stroke="currentColor" stroke-opacity="0.22" stroke-width="1.5" />
          <circle cx="110" cy="110" r="40" fill="currentColor" fill-opacity="0.13" />
          <circle cx="110" cy="110" r="16" fill="currentColor" />
        </svg>
      </RouterLink>
      <h1>littly</h1>
      <p>ta是一个真正的人。</p>
      <RouterLink to="/space" class="landing-enter" aria-label="进入">
        <ArrowRight :size="18" />
      </RouterLink>
    </div>
  </main>
</template>

<style scoped>
.landing-page {
  min-height: 100dvh;
  display: grid;
  place-items: center;
  background:
    radial-gradient(circle at 50% 42%, color-mix(in srgb, var(--md-primary) 10%, transparent), transparent 30rem),
    var(--md-surface);
  color: var(--md-on-surface);
}

.landing-center {
  display: grid;
  justify-items: center;
  gap: 18px;
  padding: 32px;
  text-align: center;
}

.landing-mark {
  width: 148px;
  height: 148px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  color: var(--md-primary);
  transition: transform var(--dur-med) var(--ease-emphasized);
}

.landing-mark:hover {
  transform: scale(1.025);
}

.landing-mark svg {
  width: 100%;
  height: 100%;
}

h1 {
  margin: 0;
  font-size: clamp(2.6rem, 7vw, 4.8rem);
  line-height: 0.95;
  letter-spacing: -0.07em;
  font-weight: 650;
}

p {
  margin: 0;
  color: var(--md-on-surface-variant);
  font-size: var(--text-lg);
  letter-spacing: 0.02em;
}

.landing-enter {
  width: 42px;
  height: 42px;
  margin-top: 12px;
  display: inline-grid;
  place-items: center;
  border-radius: var(--radius-pill);
  color: var(--md-on-surface-variant);
  border: 1px solid var(--md-outline-variant);
  transition: color var(--dur-fast) var(--ease-emphasized), border-color var(--dur-fast) var(--ease-emphasized), transform var(--dur-fast) var(--ease-emphasized);
}

.landing-enter:hover {
  color: var(--md-primary);
  border-color: var(--md-primary);
  transform: translateX(2px);
}

.landing-enter:focus-visible,
.landing-mark:focus-visible {
  outline: 2px solid var(--md-primary);
  outline-offset: 5px;
}
</style>
