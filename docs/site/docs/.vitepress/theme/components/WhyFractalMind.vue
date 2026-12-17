<script setup lang="ts">
import { computed } from 'vue'
import { withBase } from 'vitepress'
import { provideSiteMotion } from '../composables/useSiteMotion'
import { useSiteLang } from '../composables/useSiteLang'
import { SITE_CONTENT } from '../data/siteContent'
import FlagshipNav from './FlagshipNav.vue'
import FractalSculpture3D from './FractalSculpture3D.vue'
import FlagshipFooter from './FlagshipFooter.vue'

const { page, paused } = provideSiteMotion()
const { lang } = useSiteLang()
const content = computed(() => SITE_CONTENT[lang.value].whyPage)
</script>

<template>
  <div ref="page" class="fs-page" :class="{ 'is-still': paused }" :lang="lang === 'zh' ? 'zh-CN' : 'en'">
    <FlagshipNav />

    <main id="main" tabindex="-1">
      <!-- Hero Manifesto -->
      <section class="why-hero">
        <FractalSculpture3D :active-depth="1" :ambient="true" />
        <div class="fs-container why-hero-inner">
          <span class="fs-eyebrow">{{ content.eyebrow }}</span>
          <h1 class="why-h1">
            <span>{{ content.titleTop }}</span>
            <span>{{ content.titleBottom }}</span>
          </h1>
          <p class="why-sub">{{ content.subtitle }}</p>
          <div class="why-ctas">
            <a :href="withBase('/guide/quick-start')" class="fs-pill fs-pill-white">
              {{ content.ctaPrimary }}
            </a>
            <a :href="withBase('/architecture/overview')" class="fs-pill fs-pill-glass">
              {{ content.ctaSecondary }}
            </a>
          </div>
        </div>
      </section>

      <!-- Paradigm Comparison Ledger -->
      <section class="why-section">
        <div class="fs-container">
          <div class="sec-head">
            <span class="fs-eyebrow">{{ content.compareEyebrow }}</span>
            <h2 class="fs-display-title">{{ content.compareTitle }}</h2>
          </div>

          <div class="compare-ledger" data-reveal>
            <div class="cl-head">
              <span></span>
              <span class="cl-col-old">{{ content.leftCol }}</span>
              <span class="cl-col-fm">{{ content.rightCol }}</span>
            </div>
            <div v-for="(row, idx) in content.comparisons" :key="idx" class="cl-row">
              <span class="cl-idx">0{{ idx + 1 }}</span>
              <span class="cl-old">{{ row.old }}</span>
              <span class="cl-fm">{{ row.fm }}</span>
            </div>
          </div>
        </div>
      </section>

      <!-- Six Principles Architectural Blueprint Grid -->
      <section class="why-section why-section-alt">
        <div class="fs-container">
          <div class="sec-head">
            <span class="fs-eyebrow">{{ content.principlesEyebrow }}</span>
            <h2 class="fs-display-title">{{ content.principlesTitle }}</h2>
          </div>

          <div class="principles-matrix" data-reveal>
            <div v-for="pr in content.principles" :key="pr.num" class="pm-cell">
              <div class="pm-top">
                <span class="pm-num">{{ pr.num }}</span>
                <span class="pm-anchor">{{ pr.anchor }}</span>
              </div>
              <h3>{{ pr.title }}</h3>
              <p>{{ pr.summary }}</p>
            </div>
          </div>
        </div>
      </section>

      <!-- Operating Scenarios Editorial List -->
      <section class="why-section">
        <div class="fs-container">
          <div class="sec-head">
            <span class="fs-eyebrow">{{ content.scenariosEyebrow }}</span>
            <h2 class="fs-display-title">{{ content.scenariosTitle }}</h2>
          </div>

          <div class="scenarios-ledger" data-reveal>
            <article v-for="sc in content.scenarios" :key="sc.num" class="sc-row">
              <div class="sc-meta">
                <span class="sc-num">{{ sc.num }}</span>
                <span class="sc-tag">{{ sc.tag }}</span>
              </div>
              <div class="sc-content">
                <h3>{{ sc.title }}</h3>
                <p>{{ sc.summary }}</p>
                <span class="sc-proof">{{ sc.proof }}</span>
              </div>
            </article>
          </div>
        </div>
      </section>
    </main>

    <FlagshipFooter />
  </div>
</template>

<style scoped>
.why-hero {
  position: relative;
  min-height: 76svh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 132px 0 96px;
  background: var(--fs-void);
  border-bottom: 1px solid var(--fs-hairline);
  overflow: hidden;
  text-align: center;
}

.why-hero .sculpture {
  transform: scale(1.58);
  opacity: .075;
  filter: grayscale(1) sepia(.65);
  mix-blend-mode: multiply;
}

.why-hero-inner {
  position: relative;
  z-index: 2;
  max-width: 860px;
}

.why-h1 {
  font-family: var(--fs-display);
  font-size: clamp(2.6rem, 5.8vw, 4.8rem);
  font-weight: 500;
  line-height: 1.05;
  letter-spacing: -0.045em;
  color: var(--fs-ink);
  display: flex;
  flex-direction: column;
  align-items: center;
  margin-bottom: 24px;
}

.why-h1 span:last-child {
  color: var(--fs-accent);
}

.why-sub {
  margin: 0 auto 36px;
  max-width: 620px;
  text-wrap: balance;
  font-size: clamp(1rem, 1.4vw, 1.18rem);
  line-height: 1.65;
  color: var(--fs-silver);
}

.why-ctas {
  display: flex;
  justify-content: center;
  gap: 12px;
  flex-wrap: wrap;
}

.why-section {
  background: var(--fs-void);
  border-bottom: 1px solid var(--fs-hairline);
}

.why-section-alt {
  background: var(--fs-obsidian);
}

.sec-head {
  margin-bottom: 52px;
}

/* Comparison Ledger */
.compare-ledger {
  border-top: 1px solid var(--fs-hairline);
}

.cl-head,
.cl-row {
  display: grid;
  grid-template-columns: 56px repeat(2, minmax(0, 1fr));
  gap: 28px;
  padding: 20px 4px;
  border-bottom: 1px solid var(--fs-hairline);
  align-items: baseline;
}

.cl-col-old,
.cl-col-fm {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  letter-spacing: 0.08em;
  text-transform: uppercase;
}

.cl-col-old {
  color: var(--fs-muted);
}

.cl-col-fm {
  color: var(--fs-accent);
}

.cl-idx {
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  color: var(--fs-muted);
}

.cl-old {
  font-size: 0.94rem;
  line-height: 1.55;
  color: var(--fs-muted);
}

.cl-fm {
  font-size: 0.98rem;
  line-height: 1.55;
  font-weight: 500;
  color: var(--fs-ink);
}

/* Six Principles Blueprint Grid */
.principles-matrix {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  border-top: 1px solid var(--fs-hairline);
  border-left: 1px solid var(--fs-hairline);
}

.pm-cell {
  padding: 32px 28px;
  border-right: 1px solid var(--fs-hairline);
  border-bottom: 1px solid var(--fs-hairline);
  display: flex;
  flex-direction: column;
}

.pm-top {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 20px;
}

.pm-num {
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  color: var(--fs-muted);
}

.pm-anchor {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  color: var(--fs-accent);
}

.pm-cell h3 {
  font-size: 1.2rem;
  font-weight: 500;
  color: var(--fs-ink);
  margin-bottom: 10px;
}

.pm-cell p {
  margin: 0;
  font-size: 0.92rem;
  line-height: 1.6;
  color: var(--fs-silver);
}

/* Scenarios Ledger */
.scenarios-ledger {
  border-top: 1px solid var(--fs-hairline);
}

.sc-row {
  display: grid;
  grid-template-columns: 280px minmax(0, 1fr);
  gap: 36px;
  padding: 36px 4px;
  border-bottom: 1px solid var(--fs-hairline);
}

.sc-meta {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.sc-num {
  font-family: var(--vp-font-family-mono);
  font-size: 0.76rem;
  color: var(--fs-muted);
}

.sc-tag {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  letter-spacing: 0.06em;
  color: var(--fs-accent);
}

.sc-content h3 {
  font-size: 1.35rem;
  font-weight: 500;
  letter-spacing: -0.02em;
  color: var(--fs-ink);
  margin-bottom: 10px;
}

.sc-content p {
  margin: 0 0 14px;
  font-size: 0.96rem;
  line-height: 1.65;
  color: var(--fs-silver);
  max-width: 680px;
}

.sc-proof {
  font-family: var(--vp-font-family-mono);
  font-size: 0.76rem;
  color: var(--fs-muted);
}

@media (max-width: 960px) {
  .principles-matrix {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .sc-row {
    grid-template-columns: 1fr;
    gap: 14px;
  }
}

@media (max-width: 640px) {
  .why-hero {
    padding: 112px 0 72px;
  }
  .cl-head,
  .cl-row {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px;
    overflow-wrap: anywhere;
  }
  .cl-idx, .cl-head > :first-child { display: none; }
  .why-hero .sculpture { transform: scale(1.36); }
  .why-h1 { font-size: clamp(1.75rem, 8.2vw, 3rem); }
  .principles-matrix {
    grid-template-columns: 1fr;
  }
}
</style>
