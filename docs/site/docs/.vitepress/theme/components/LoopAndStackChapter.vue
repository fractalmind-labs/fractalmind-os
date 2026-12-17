<script setup lang="ts">
import { computed, ref } from 'vue'
import { BookOpen, ChevronLeft, ChevronRight, Cpu, FileCheck, Radio, RefreshCw, ShieldCheck, Target } from '@lucide/vue'
import { withBase } from 'vitepress'
import { useSiteLang } from '../composables/useSiteLang'
import { SITE_CONTENT } from '../data/siteContent'

const { lang } = useSiteLang()
const content = computed(() => SITE_CONTENT[lang.value].loopAndStack)

const stageIcons = [Radio, BookOpen, Target, ShieldCheck, Cpu, FileCheck, RefreshCw]
const activeStageIdx = ref(0)
function step(direction: number) {
  const n = content.value.stages.length
  activeStageIdx.value = (activeStageIdx.value + direction + n) % n
}
const activeStage = computed(() => content.value.stages[activeStageIdx.value] || content.value.stages[0])
</script>

<template>
  <section class="loop-stack-chapter">
    <div class="fs-container">
      <!-- Part A: Living 7-Stage Control Loop -->
      <div class="loop-block">
        <div class="block-head">
          <span class="fs-eyebrow">{{ content.loopEyebrow }}</span>
          <h2 class="fs-display-title">{{ content.loopTitle }}</h2>
          <p class="fs-lead">{{ content.loopSubtitle }}</p>
        </div>

        <div
          class="loop-rail"
          data-flow
          role="group"
          :aria-label="content.loopTitle"
          :style="{ '--progress': activeStageIdx / (content.stages.length - 1) }"
        >
          <button
            v-for="(stage, idx) in content.stages"
            :key="stage.num"
            type="button"
            class="rail-step"
            :class="{ active: activeStageIdx === idx, passed: idx < activeStageIdx }"
            :style="{ '--arrival': idx + 's' }"
            :aria-label="stage.num + ' ' + stage.name"
            aria-controls="stage-detail"
            :aria-pressed="activeStageIdx === idx"
            @click="activeStageIdx = idx"
          >
            <span class="step-icon"><component :is="stageIcons[idx]" :size="18" :stroke-width="1.65" /></span>
            <span class="rs-num">{{ stage.num }}</span>
            <span class="rs-name">{{ stage.name }}</span>
          </button>
        </div>

        <div class="rail-inspector">
          <div class="ri-controls">
            <button type="button" :aria-label="lang === 'zh' ? '上一步' : 'Previous step'" @click="step(-1)">
              <ChevronLeft :size="18" />
            </button>
            <button type="button" :aria-label="lang === 'zh' ? '下一步' : 'Next step'" @click="step(1)">
              <ChevronRight :size="18" />
            </button>
          </div>
          <div id="stage-detail" aria-live="polite" aria-atomic="true">
            <div :key="activeStage.num" class="ri-body">
              <h3>{{ activeStage.num }} · {{ activeStage.name }}</h3>
              <p class="ri-summary">{{ activeStage.summary }}</p>
              <div class="trace">
                <span class="ri-meta">{{ activeStage.boundary }} · {{ activeStage.owner }}</span>
                <code>{{ activeStage.trace }}</code>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Part B: Swiss 1px-Hairline Monorepo Index -->
      <div class="stack-block">
        <div class="block-head">
          <span class="fs-eyebrow">{{ content.stackEyebrow }}</span>
          <h2 class="fs-display-title">{{ content.stackTitle }}</h2>
        </div>

        <div class="stack-ledger">
          <a
            v-for="row in content.stackRows"
            :key="row.num"
            :href="withBase(row.href)"
            class="stack-row"
          >
            <span class="sr-num">{{ row.num }}</span>
            <strong class="sr-name">{{ row.name }}</strong>
            <span class="sr-surface">{{ row.surface }}</span>
            <span class="sr-summary">{{ row.summary }}</span>
            <span class="sr-arrow" aria-hidden="true">→</span>
          </a>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.loop-stack-chapter {
  background: var(--fs-obsidian);
  border-bottom: 1px solid var(--fs-hairline);
}

.loop-block {
  margin-bottom: clamp(64px, 6vw, 92px);
}
.block-head { margin-bottom: 34px; }
.loop-rail {
  --axis: 27px;
  --stride: calc(100% / 7);
  position: relative;
  isolation: isolate;
  display: grid;
  grid-template-columns: repeat(7, minmax(0, 1fr));
  margin-inline: -1.5%;
  background: linear-gradient(var(--fs-hairline-strong), var(--fs-hairline-strong))
    center var(--axis) / calc(100% - var(--stride)) 1px no-repeat;
}
.loop-rail::before, .loop-rail::after {
  content: '';
  position: absolute;
  pointer-events: none;
}
/* The solid line always tracks the user's selection. */
.loop-rail::before {
  inset-inline: calc(var(--stride) / 2);
  top: var(--axis);
  height: 1px;
  background: var(--fs-orange);
  transform: scaleX(var(--progress));
  transform-origin: left;
  transition: transform .55s cubic-bezier(.2,.78,.22,1);
}
/* The passing signal visits the seven stations at one-second intervals. */
.loop-rail::after {
  z-index: 1;
  left: 0;
  top: calc(var(--axis) - 4px);
  height: 9px;
  width: var(--stride);
  opacity: 0;
  background:
    radial-gradient(circle, var(--fs-accent) 2.5px, transparent 3.5px),
    linear-gradient(90deg, transparent 12%, var(--fs-orange) 50%, transparent 50%)
      center / 100% 2px no-repeat;
  animation: forward 7.5s linear infinite;
}
@keyframes forward {
  from { opacity: 0; transform: translateX(0); }
  3%, 77% { opacity: 1; }
  80%, 100% { opacity: 0; transform: translateX(600%); }
}
.rail-step {
  position: relative;
  padding: 5px 0 18px;
  display: flex;
  align-items: center;
  flex-direction: column;
  gap: 6px;
  font-size: .95rem;
  font-weight: 500;
  line-height: 1.3;
  color: var(--fs-muted);
  transition: color .25s;
}
.step-icon {
  position: relative;
  z-index: 2;
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border: 1px solid var(--fs-hairline-strong);
  border-radius: 50%;
  background-color: var(--fs-obsidian);
  margin-bottom: 4px;
  transition: border-color .25s, background-color .25s, color .25s, transform .38s cubic-bezier(.2,.78,.22,1);
}
.step-icon::before {
  content: '';
  position: absolute;
  inset: -1px;
  border-radius: inherit;
  border: 1px solid var(--fs-orange);
  pointer-events: none;
  opacity: 0;
  animation: arrival 7.5s ease-out var(--arrival) infinite;
}
@keyframes arrival {
  from { transform: scale(1); opacity: 0; }
  1.5% { opacity: .8; }
  12%, 100% { transform: scale(1.42); opacity: 0; }
}
.rail-step:is(:hover, .active) { color: var(--fs-ink); }
.rail-step:is(:hover, .passed) .step-icon { color: var(--fs-accent); border-color: var(--fs-orange); }
.rail-step.active .step-icon {
  color: var(--fs-paper);
  border-color: var(--fs-accent);
  background-color: var(--fs-accent);
  transform: scale(1.08);
}
.rs-num {
  font: .71rem/1.2 var(--vp-font-family-mono);
  color: var(--fs-muted);
}
.rail-step.active .rs-num { color: var(--fs-accent); }
.rail-inspector {
  position: relative;
  margin-top: 12px;
  border-block: 1px solid var(--fs-hairline-strong);
}
.ri-controls {
  position: absolute;
  top: 18px;
  right: 0;
  display: flex;
  gap: 8px;
  z-index: 1;
}
.ri-controls button {
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  border-radius: 50%;
  border: 1px solid var(--fs-hairline-strong);
  color: var(--fs-silver);
}
.ri-controls button:hover { color: var(--fs-accent); background: var(--fs-glass-hover); }
.ri-body {
  display: grid;
  grid-template-columns: minmax(0, .9fr) minmax(0, 1fr);
  align-items: start;
  gap: 14px 6%;
  padding-block: 24px 28px;
  animation: fs-appear .38s ease-out;
}
.ri-body h3 {
  grid-column: 1 / -1;
  padding-right: 98px;
  color: var(--fs-ink);
  font-size: 1.22rem;
  line-height: 1.5;
  font-weight: 500;
}
.ri-summary { margin: 0; line-height: 1.65; color: var(--fs-silver); }
.trace {
  display: grid;
  gap: 8px;
  border-left: 1px solid var(--fs-orange);
  padding-left: 18px;
  font: .8rem/1.6 var(--vp-font-family-mono);
  color: var(--fs-accent);
  overflow-wrap: anywhere;
}
.ri-meta { color: var(--fs-muted); font-size: .76rem; }
.stack-ledger {
  border-top: 1px solid var(--fs-hairline);
}

.stack-row {
  display: grid;
  grid-template-columns: 44px 210px 175px minmax(0, 1fr) 24px;
  align-items: center;
  gap: 20px;
  padding: 18px 4px;
  border-bottom: 1px solid var(--fs-hairline);
  transition: background-color 0.2s ease, padding-left 0.2s ease;
}

.stack-row:hover {
  background: var(--fs-glass-hover);
}

.stack-row:focus-visible {
  outline: 2px solid var(--fs-accent);
  outline-offset: -2px;
}

.sr-num {
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  color: var(--fs-muted);
}

.sr-name {
  font-size: 1.05rem;
  font-weight: 500;
  color: var(--fs-ink);
}

.sr-surface {
  font-family: var(--vp-font-family-mono);
  font-size: 0.76rem;
  color: var(--fs-accent);
}

.sr-summary {
  font-size: 0.92rem;
  line-height: 1.5;
  color: var(--fs-silver);
}

.sr-arrow {
  font-size: 1rem;
  color: var(--fs-muted);
  text-align: right;
  transition: transform 0.18s ease, color 0.18s ease;
}

.stack-row:hover .sr-arrow {
  color: var(--fs-accent);
  transform: translateX(4px);
}

@media (max-width: 960px) {
  .ri-body { grid-template-columns: minmax(0, 1fr); }
  .rs-name { font-size: .8rem; }
  .stack-row {
    grid-template-columns: minmax(0, 1fr) auto 20px;
    gap: 6px 12px;
    padding: 16px 0;
  }
  .sr-num { display: none; }
  .sr-summary { grid-column: 1 / 3; }
  .sr-arrow { grid-row: 1; grid-column: 3; }
}
@media (max-width: 680px) {
  .loop-rail { --axis: 22px; }
  .rs-name { display: none; }
  .step-icon { width: 34px; height: 34px; }
  .step-icon svg { width: 16px; height: 16px; }
  .rail-step { padding-bottom: 6px; }
  .ri-body h3 { font-size: 1.08rem; }
  .ri-summary { font-size: .95rem; }
  .sr-surface { grid-column: 1 / 3; }
  .sr-name { font-size: 1rem; }
  .sr-summary { font-size: .86rem; }
  .stack-row { grid-template-columns: minmax(0, 1fr) 20px; gap: 4px 8px; }
  .sr-arrow { grid-column: 2; }
}
</style>
