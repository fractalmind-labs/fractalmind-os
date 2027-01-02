<script setup lang="ts">
import { computed, ref } from 'vue'
import { Box, Boxes, Network, Workflow, Rotate3D, Trees } from '@lucide/vue'
import { withBase } from 'vitepress'
import { useSiteLang } from '../composables/useSiteLang'
import { SITE_CONTENT } from '../data/siteContent'
import FractalSculpture3D from './FractalSculpture3D.vue'
import LivingCanopy from './LivingCanopy.vue'

const { lang } = useSiteLang()
const content = computed(() => SITE_CONTENT[lang.value].hero)
const firstLine = computed(() => content.value.titleTop + (lang.value === 'en' ? ' ' : ''))
const period = computed(() => lang.value === 'zh' ? '。' : '.')
const activeDepth = ref(2)
const showModel = ref(false)

function exploreDepth(depth: number) {
  activeDepth.value = depth
  showModel.value = true
}

const icons = [Box, Boxes, Network, Workflow]
</script>

<template>
  <section class="spatial-hero" aria-labelledby="hero-title">
    <div class="fs-container hero-stage">
      <div class="hero-main">
        <div class="hero-copy">
          <p class="hero-status">{{ content.status }}</p>
          <h1 id="hero-title" class="hero-h1" :aria-label="firstLine + content.titleBottom + period">
            <span>{{ firstLine }}</span>
            <span>{{ content.titleBottom }}<span class="period">{{ period }}</span></span>
          </h1>
          <p class="hero-sub">{{ content.subtitle }}</p>
          <div class="hero-ctas">
            <a :href="withBase('/guide/quick-start')" class="fs-pill fs-pill-white">
              {{ content.ctaPrimary }} <span class="vpi-arrow-right" aria-hidden="true" />
            </a>
            <a :href="withBase('/guide/app-example')" class="fs-pill fs-pill-glass">
              {{ content.ctaSecondary }} <span class="vpi-arrow-right" aria-hidden="true" />
            </a>
          </div>
        </div>
        <div class="hero-art" :class="{ interactive: showModel }">
          <FractalSculpture3D v-if="showModel" :active-depth="activeDepth" />
          <LivingCanopy v-else />
          <button class="view-switch" type="button" @click="showModel = !showModel">
            <template v-if="showModel">
              <Trees :size="16" aria-hidden="true" />
              {{ lang === 'zh' ? '分形树' : 'Fractal tree' }}
            </template>
            <template v-else>
              <Rotate3D :size="16" aria-hidden="true" />
              {{ lang === 'zh' ? '探索 3D 模型' : 'Explore in 3D' }}
            </template>
          </button>
        </div>
      </div>

      <div class="depth-dock" role="group" :aria-label="content.depthPrompt" :style="{ '--level': activeDepth }">
        <button
          v-for="item in content.depths"
          :key="item.code"
          type="button"
          class="depth-tab"
          :aria-label="(lang === 'zh' ? '查看三维模型，' : 'Explore in 3D, ') + item.code + ' ' + item.label + ' · ' + item.readout"
          :aria-pressed="activeDepth === item.index"
          @click="exploreDepth(item.index)"
        >
          <span class="depth-label">
            <component :is="icons[item.index]" :size="18" :stroke-width="1.6" aria-hidden="true" />
            <span class="depth-code">{{ item.code }}</span>{{ item.label }}
          </span>
          <span class="depth-description">{{ item.readout }}</span>
        </button>
      </div>
      <p class="mobile-readout" aria-live="polite">{{ content.depths[activeDepth].readout }}</p>
    </div>
  </section>
</template>

<style scoped>
.spatial-hero {
  background: var(--fs-void);
  border-bottom: 1px solid var(--fs-hairline);
  overflow: clip;
}
.hero-stage {
  display: flex;
  flex-direction: column;
  min-height: min(100svh, 960px, 60vw + 192px);
  padding-top: 72px;
}
.hero-main {
  flex: 1;
  display: flex;
  position: relative;
  align-items: center;
  padding-block: clamp(64px, 8vh, 110px);
}
.hero-copy {
  width: 51%;
  z-index: 1;
  pointer-events: none;
}
.hero-copy > * { pointer-events: auto; }
.hero-status {
  display: flex;
  align-items: center;
  gap: 12px;
  font: 500 .78rem/1.4 var(--vp-font-family-mono);
  color: var(--fs-accent);
  text-transform: uppercase;
  letter-spacing: .115em;
  margin: 0 0 25px;
}
.hero-status::before {
  content: '';
  width: 30px;
  height: 1px;
  background: currentColor;
}
.hero-h1 {
  font-family: var(--fs-display);
  font-size: clamp(3rem, 7.5vw, 6rem);
  font-weight: 550;
  font-optical-sizing: auto;
  line-height: .98;
  letter-spacing: -.046em;
  color: var(--fs-ink);
}
/* Keep a single sentence when copied, with each line animated separately. */
.hero-h1 > span {
  display: inline-block;
  width: 100%;
  vertical-align: top;
  white-space: pre;
}
.hero-h1:lang(zh) {
  font-size: clamp(3rem, 6.85vw, 5.95rem);
  font-weight: 670;
  line-height: 1.13;
  letter-spacing: -.05em;
}
.period { color: var(--fs-orange); }
.period:lang(zh) { display: inline-block; width: .48em; }
.hero-sub {
  margin: 27px 0 34px;
  max-width: min(90%, 465px);
  font-size: clamp(1.04rem, 1.4vw, 1.21rem);
  line-height: 1.56;
  color: var(--fs-silver);
  text-wrap: balance;
}
.hero-ctas { display: flex; gap: 14px; flex-wrap: wrap; }
.hero-ctas .fs-pill { height: 50px; padding: 0 23px; gap: 14px; font-size: .96rem; }
.hero-ctas .fs-pill-white { background: var(--fs-accent); color: white; }
.hero-ctas .fs-pill-white:hover { background: #97280f; }
.hero-ctas [class^='vpi-'] { font-size: 1.15em; }
.hero-art {
  position: absolute;
  inset: 0 auto 0 51%;
  width: calc(50vw - 1%);
}
.hero-art.interactive { left: 47%; width: 58%; }
.view-switch {
  position: absolute;
  z-index: 1;
  bottom: 4%;
  left: 0;
  display: inline-flex;
  align-items: center;
  gap: .55rem;
  min-height: 40px;
  padding: 0 13px;
  background: var(--fs-paper);
  color: var(--fs-ink);
  border: 1px solid var(--fs-hairline-strong);
  border-radius: 7px;
  font-size: .82rem;
  font-weight: 500;
  transition: border-color .3s, color .3s;
}
.view-switch svg { transition: transform .5s cubic-bezier(.2,.78,.22,1); }
.view-switch:hover svg { transform: rotate(-24deg); }
.view-switch:hover { color: var(--fs-accent); border-color: currentColor; }
.interactive .view-switch { bottom: auto; top: 6%; left: auto; right: 9%; }
.depth-dock {
  position: relative;
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
}
.depth-dock::after {
  content: '';
  position: absolute;
  top: 0;
  left: 0;
  width: 25%;
  height: 1px;
  pointer-events: none;
  background: var(--fs-orange);
  transform: translateX(calc(var(--level) * 100%));
  transition: transform .65s cubic-bezier(.18,.82,.24,1);
}
.depth-tab {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 10px;
  text-align: left;
  padding: clamp(20px, 3vh, 32px) 5% clamp(22px, 4vh, 40px) 0;
  position: relative;
  border-top: 1px solid var(--fs-hairline-strong);
  color: var(--fs-silver);
  transition: color .2s, border-color .2s;
}
.depth-tab::before {
  content: '';
  position: absolute;
  width: 7px;
  height: 7px;
  left: 0;
  top: -4px;
  background: var(--fs-muted);
}
.depth-tab:is(:hover, [aria-pressed=true]) {
  color: var(--fs-ink);
}
.depth-tab:hover { border-color: var(--fs-orange); }
.depth-tab[aria-pressed=true]::before { background: var(--fs-orange); }
.mobile-readout { display: none; }
.depth-label svg { color: var(--fs-muted); transition: color .25s, transform .3s; }
.depth-tab:hover .depth-label svg { transform: translateY(-2px); }
.depth-label { display: flex; gap: 10px; align-items: center; font-size: clamp(.94rem, 1.3vw, 1.1rem); font-weight: 550; letter-spacing: -.025em; }
.depth-code { color: var(--fs-muted); font: 500 .82rem/1.3 var(--vp-font-family-mono); letter-spacing: 0; }
.depth-tab[aria-pressed=true] :is(.depth-code, svg) { color: var(--fs-accent); }
.depth-description { text-wrap: pretty; font-size: .9rem; line-height: 1.55; color: var(--fs-muted); max-width: 245px; }
.depth-tab[aria-pressed=true] .depth-description { color: var(--fs-silver); }
@media (prefers-reduced-motion: no-preference) {
  .hero-status, .hero-h1 > span, .hero-sub, .hero-ctas, .depth-tab {
    animation: fs-rise .85s cubic-bezier(.16,1,.3,1) backwards;
  }
  .hero-h1 > span:first-child { animation-delay: 55ms; }
  .hero-h1 > span:last-child { animation-delay: 120ms; }
  .hero-sub { animation-delay: 175ms; }
  .hero-ctas { animation-delay: 230ms; }
  .depth-tab { animation-delay: 260ms; }
  .depth-tab:nth-child(2) { animation-delay: 310ms; }
  .depth-tab:nth-child(3) { animation-delay: 360ms; }
  .depth-tab:nth-child(4) { animation-delay: 410ms; }
}
@media (min-width: 861px) and (max-height: 800px) {
  .hero-main { padding-block: 47px; }
}
@media (max-width: 860px) {
  .hero-main { flex-direction: column; padding-block: 35px 0; }
  .hero-stage { padding-block: 64px 19px; min-height: min(100svh, 960px); }
  .hero-copy { align-self: flex-start; width: 100%; }
  .hero-status { font-size: .7rem; margin-bottom: 16px; }
  .hero-h1 { font-size: clamp(2.6rem, 13.9vw, 5.1rem); }
  .hero-h1:lang(zh) { font-size: clamp(2.8rem, 13.1vw, 4.5rem); }
  .hero-sub { margin: 18px 0 22px; font-size: 1rem; line-height: 1.5; text-wrap: pretty; max-width: 31rem; }
  .hero-ctas { gap: 10px; }
  .hero-ctas .fs-pill { height: 45px; padding-inline: clamp(12px, 4vw, 20px); gap: 10px; font-size: .88rem; }
  .hero-art, .hero-art.interactive {
    position: relative;
    inset: auto;
    width: 100vw;
    margin-top: 24px;
    height: clamp(270px, 70vw, 400px);
  }
  .hero-art:not(.interactive) {
    overflow: clip;
    flex-grow: 1;
    max-height: 110vw;
    margin-top: auto;
  }
  .hero-art.interactive { height: clamp(330px, 47svh, 440px); }
  .view-switch { left: 20px; bottom: 16px; padding: 0 10px; font-size: .75rem; }
  .interactive .view-switch { top: 0; right: 20px; }
  .depth-tab { padding: 12px 1px 6px; align-items: center; }
  .depth-tab::before { left: calc(50% - 3.5px); }
  .depth-label { font-size: .9rem; gap: 6px; align-items: center; }
  .depth-code { font-size: .72rem; }
  .depth-description, .depth-label svg { display: none; }
  .mobile-readout {
    display: block;
    margin: 6px auto 0;
    color: var(--fs-muted);
    font-size: .83rem;
    text-align: center;
    text-wrap: balance;
  }
}
@media (max-width: 660px) {
  .depth-label { flex-direction: column; gap: 1px; font-size: clamp(.7rem, 3.1vw, .85rem); }
  .depth-tab { padding: 10px 0 4px; }
  .depth-label:lang(zh) { font-size: clamp(.78rem, 3.55vw, .95rem); }
  .mobile-readout:lang(en) { min-height: 2.85em; }
}
@media (max-width: 480px) {
  .hero-main { padding-top: 29px; }
  .hero-status { margin-bottom: 10px; }
  .hero-sub:lang(zh) { font-size: clamp(.87rem, 3.95vw, 1rem); }
}
@media (max-width: 360px) {
  .hero-ctas { gap: 8px; }
  .hero-ctas .fs-pill { padding-inline: 10px; }
}
</style>
