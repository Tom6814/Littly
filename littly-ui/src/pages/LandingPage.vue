<script setup lang="ts">
import { ArrowDown, ArrowRight } from 'lucide-vue-next'
</script>

<template>
  <main class="landing-page">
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
</style>
