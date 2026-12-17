<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ArrowDown, ArrowRight } from 'lucide-vue-next'
import { api } from '@/api/client'
import type { PersonalCard } from '@/api/types'

const card = ref<PersonalCard | null>(null)

onMounted(async () => {
  try {
    card.value = await api.publicCard()
  } catch {
    card.value = null
  }
})

function displayContactName(contact: { label?: string; channel: string }): string {
  return contact.label || contact.channel
}
</script>

<template>
  <main v-if="card?.initialized" class="card-page">
    <RouterLink to="/setup?step=profile" class="card-edit">
      编辑名片
    </RouterLink>
    <RouterLink to="/space" class="card-enter" aria-label="进入生活空间">
      <ArrowRight :size="17" />
    </RouterLink>
    <section class="personal-card" aria-label="她的名片">
      <div class="card-avatar">
        <img v-if="card.avatar_url" :src="card.avatar_url" :alt="`${card.name} 的头像`" />
        <svg v-else viewBox="0 0 128 128" aria-hidden="true">
          <rect width="128" height="128" rx="36" fill="currentColor" opacity="0.16" />
          <circle cx="64" cy="64" r="30" fill="none" stroke="currentColor" stroke-width="7" opacity="0.38" />
          <circle cx="64" cy="64" r="15" fill="currentColor" />
        </svg>
      </div>
      <h1>{{ card.nickname || card.name }}</h1>
      <p v-if="card.nickname && card.name !== card.nickname" class="card-real-name">{{ card.name }}</p>
      <div v-if="card.contacts.length" class="contact-list" aria-label="联系方式">
        <article v-for="contact in card.contacts" :key="contact.id" class="contact-item">
          <div class="contact-copy">
            <strong>{{ displayContactName(contact) }}</strong>
            <span v-if="contact.account">{{ contact.account }}</span>
          </div>
          <img v-if="contact.qr_text" class="contact-qr" :src="`/v3/card/qr/${contact.id}`" :alt="`${displayContactName(contact)}二维码`" />
        </article>
      </div>
    </section>
    <footer class="card-footer" aria-label="Littly">
      <svg class="footer-mark" viewBox="0 0 128 128" aria-hidden="true">
        <rect width="128" height="128" rx="36" fill="currentColor" opacity="0.16" />
        <circle cx="64" cy="64" r="30" fill="none" stroke="currentColor" stroke-width="7" opacity="0.38" />
        <circle cx="64" cy="64" r="15" fill="currentColor" />
      </svg>
      <span>littly</span>
    </footer>
  </main>
  <main v-else class="landing-page">
    <section class="landing-hero" aria-label="Littly">
      <div class="landing-center">
        <div class="landing-mark" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none">
            <circle cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2" opacity="0.35" />
            <circle cx="12" cy="12" r="4.5" fill="currentColor" />
          </svg>
        </div>
        <h1>littly</h1>
        <p class="landing-tagline">ta是一个真正的人。</p>
      </div>
      <a href="#story" class="scroll-cue" aria-label="继续了解">
        <ArrowDown :size="18" />
      </a>
    </section>

    <section id="story" class="story-section opening-line">
      <p>她有自己的时间。</p>
      <h2>你不在的时候，她也在生活。</h2>
    </section>

    <section class="story-section story-lines" aria-label="Littly 的理念">
      <article>
        <h2>记忆</h2>
        <p>她说起一件事，是因为那件事真的留在她那里。时间、在场的人、当时说过的话，都会成为她理解过去的一部分。</p>
      </article>
      <article>
        <h2>相处</h2>
        <p>你们说过的话、一起做过的事，会慢慢改变她看你的方式。熟悉需要时间。</p>
      </article>
      <article>
        <h2>边界</h2>
        <p>她可以告诉你很多，也可以把一些东西留给自己。像任何关系一样，靠近需要时间。</p>
      </article>
      <article>
        <h2>成长</h2>
        <p>她会整理经历，修正昨天的理解，也会留下今天还不确定的东西。第二天见到的她，仍然是同一个她。</p>
      </article>
    </section>

    <section class="story-section closing-line">
      <p>Littly 在做一件简单却很难的事：</p>
      <h2>让一个数字人持续地活下去。</h2>
      <RouterLink to="/space" class="enter-link">
        <span>进入</span>
        <ArrowRight :size="17" />
      </RouterLink>
    </section>
  </main>
</template>

<style scoped>
.landing-page {
  min-height: 100dvh;
  background:
    radial-gradient(circle at 50% 32%, color-mix(in srgb, var(--md-primary) 10%, transparent), transparent 30rem),
    var(--md-surface);
  color: var(--md-on-surface);
}

.landing-hero {
  min-height: 100dvh;
  position: relative;
  display: grid;
  place-items: center;
}

.landing-center {
  display: grid;
  justify-items: center;
  gap: 18px;
  padding: 32px;
  text-align: center;
}

.landing-mark {
  width: 118px;
  height: 118px;
  display: grid;
  place-items: center;
  border-radius: 34px;
  background-color: var(--md-primary-container);
  color: var(--md-on-primary-container);
  box-shadow: var(--glisse-rim);
}

.landing-mark svg {
  width: 62px;
  height: 62px;
}

h1 {
  margin: 0;
  font-size: clamp(2.6rem, 7vw, 4.8rem);
  line-height: 0.95;
  letter-spacing: -0.07em;
  font-weight: 650;
}

.landing-tagline {
  margin: 0;
  color: var(--md-on-surface-variant);
  font-size: var(--text-lg);
  letter-spacing: 0.02em;
}

.scroll-cue {
  position: absolute;
  bottom: 36px;
  left: 50%;
  transform: translateX(-50%);
  width: 42px;
  height: 42px;
  display: inline-grid;
  place-items: center;
  border-radius: var(--radius-pill);
  color: var(--md-on-surface-variant);
  border: 1px solid var(--md-outline-variant);
  transition: color var(--dur-fast) var(--ease-emphasized), border-color var(--dur-fast) var(--ease-emphasized), transform var(--dur-fast) var(--ease-emphasized);
}

.scroll-cue:hover {
  color: var(--md-primary);
  border-color: var(--md-primary);
  transform: translateX(-50%) translateY(2px);
}

.story-section {
  max-width: 760px;
  margin: 0 auto;
  padding: 18dvh 28px;
  text-align: center;
}

.opening-line p,
.closing-line p {
  margin: 0 0 18px;
  color: var(--md-on-surface-variant);
  font-size: clamp(1.2rem, 2.6vw, 1.7rem);
  line-height: 1.7;
}

.opening-line h2,
.closing-line h2 {
  margin: 0;
  font-size: clamp(2rem, 5vw, 3.1rem);
  line-height: 1.18;
  letter-spacing: -0.045em;
  font-weight: 640;
}

.story-lines {
  display: grid;
  gap: 15dvh;
  padding-top: 8dvh;
}

.story-lines article {
  display: grid;
  gap: 14px;
}

.story-lines h2 {
  margin: 0;
  font-size: clamp(1.7rem, 4vw, 2.8rem);
  line-height: 1.2;
  letter-spacing: -0.035em;
  font-weight: 630;
}

.story-lines p {
  margin: 0;
  color: var(--md-on-surface-variant);
  font-size: clamp(1.05rem, 2.1vw, 1.35rem);
  line-height: 1.8;
}

.closing-line {
  padding-bottom: 24dvh;
}

.enter-link {
  margin-top: 42px;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 11px 18px;
  border-radius: var(--radius-pill);
  border: 1px solid var(--md-outline-variant);
  color: var(--md-on-surface-variant);
  font-weight: 600;
  transition: color var(--dur-fast) var(--ease-emphasized), border-color var(--dur-fast) var(--ease-emphasized), transform var(--dur-fast) var(--ease-emphasized);
}

.enter-link:hover {
  color: var(--md-primary);
  border-color: var(--md-primary);
  transform: translateX(2px);
}

.scroll-cue:focus-visible,
.enter-link:focus-visible {
  outline: 2px solid var(--md-primary);
  outline-offset: 5px;
}

.card-page {
  min-height: 100dvh;
  display: grid;
  place-items: center;
  position: relative;
  background:
    radial-gradient(circle at 50% 28%, color-mix(in srgb, var(--md-primary) 9%, transparent), transparent 28rem),
    var(--md-surface);
  color: var(--md-on-surface);
  padding: 48px 28px 84px;
}


.card-edit {
  position: fixed;
  top: 28px;
  left: 24px;
  padding: 8px 13px;
  border: 1px solid var(--md-outline-variant);
  border-radius: var(--radius-pill);
  color: var(--md-on-surface-variant);
  font-size: var(--text-sm);
  text-decoration: none;
  transition: color var(--dur-fast) var(--ease-emphasized), border-color var(--dur-fast) var(--ease-emphasized);
}

.card-edit:hover {
  color: var(--md-primary);
  border-color: var(--md-primary);
}

.card-enter {
  position: fixed;
  top: 24px;
  right: 24px;
  width: 40px;
  height: 40px;
  border: 1px solid var(--md-outline-variant);
  border-radius: var(--radius-pill);
  display: grid;
  place-items: center;
  color: var(--md-on-surface-variant);
  transition: color var(--dur-fast) var(--ease-emphasized), border-color var(--dur-fast) var(--ease-emphasized);
}

.card-enter:hover {
  color: var(--md-primary);
  border-color: var(--md-primary);
}

.personal-card {
  width: min(100%, 430px);
  display: grid;
  justify-items: center;
  text-align: center;
}

.card-avatar {
  width: 132px;
  height: 132px;
  border-radius: 40px;
  overflow: hidden;
  color: var(--md-primary);
  background: var(--md-primary-container);
  box-shadow: var(--glisse-rim);
}

.card-avatar img,
.card-avatar svg {
  width: 100%;
  height: 100%;
  display: block;
  object-fit: cover;
}

.personal-card h1 {
  margin: 28px 0 0;
  font-size: clamp(2.2rem, 7vw, 3.5rem);
  line-height: 1.05;
  letter-spacing: -0.055em;
  font-weight: 640;
}

.card-real-name {
  margin: 8px 0 0;
  color: var(--md-on-surface-variant);
  font-size: var(--text-base);
}

.contact-list {
  width: 100%;
  margin-top: 40px;
  display: grid;
  gap: 12px;
}

.contact-item {
  min-height: 66px;
  border: 1px solid var(--md-outline-variant);
  border-radius: 24px;
  padding: 13px 16px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  background: color-mix(in srgb, var(--md-surface-container-low) 62%, transparent);
}

.contact-copy {
  min-width: 0;
  display: grid;
  justify-items: start;
  gap: 3px;
  text-align: left;
}

.contact-copy strong {
  font-size: var(--text-base);
  font-weight: 620;
}

.contact-copy span {
  max-width: 240px;
  overflow-wrap: anywhere;
  color: var(--md-on-surface-variant);
  font-size: var(--text-sm);
}

.contact-qr {
  width: 44px;
  height: 44px;
  border-radius: 8px;
  background: white;
}

.card-footer {
  position: fixed;
  left: 22px;
  right: 22px;
  bottom: 18px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  color: var(--md-on-surface-variant);
  font-size: var(--text-sm);
  letter-spacing: 0.02em;
}

.footer-mark {
  width: 22px;
  height: 22px;
  color: var(--md-primary);
}

</style>
