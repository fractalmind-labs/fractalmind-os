<script setup lang="ts">
import { computed, ref } from 'vue'
import { AppWindow, Check, ChevronDown, Cpu, ShieldCheck } from '@lucide/vue'
import { withBase } from 'vitepress'
import { useSiteLang } from '../composables/useSiteLang'
import { SITE_CONTENT } from '../data/siteContent'

const { lang } = useSiteLang()
const content = computed(() => SITE_CONTENT[lang.value].spatialPlanes)

const icons = { application: AppWindow, authority: ShieldCheck, execution: Cpu }
// One grid unit is 10. Both paths cross underneath the chip at (60, 60).
const routes = ['M60 0V20H50V50H20V60H0', 'M120 60H100V70H70V100H60V120']
const activePlaneId = ref<'application' | 'authority' | 'execution'>('authority')
const activePlane = computed(
  () => content.value.planes.find((p) => p.id === activePlaneId.value) || content.value.planes[1],
)
</script>

<template>
  <section class="planes-chapter">
    <div class="fs-container">
      <div class="planes-head">
        <div>
          <span class="fs-eyebrow">{{ content.eyebrow }}</span>
          <h2 class="fs-display-title">{{ content.title }}</h2>
        </div>
        <p class="fs-lead">{{ content.subtitle }}</p>
      </div>

      <div class="planes-stage">
        <div class="isometric-arena" data-flow role="group" :aria-label="content.title">
          <div class="iso-beam" aria-hidden="true"><span /><span /></div>
          <button
            v-for="plane in content.planes"
            :key="plane.id"
            type="button"
            class="iso-slab"
            :aria-pressed="activePlaneId === plane.id"
            aria-controls="plane-details"
            @click="activePlaneId = plane.id"
          >
            <span class="slab-label">
              <span class="slab-index">{{ plane.index }}</span>{{ plane.title }}
            </span>
            <span class="slab-art" aria-hidden="true">
              <span class="slab-face">
                <svg class="circuit" viewBox="0 0 120 120" fill="none" aria-hidden="true">
                  <path v-for="route in routes" :key="route" :d="route" />
                  <path v-for="route in routes" :key="'signal-' + route"
                    :d="route" class="signal" pathLength="100" />
                </svg>
                <span class="chip">
                  <component :is="icons[plane.id]" :stroke-width="1.35" />
                </span>
              </span>
            </span>
          </button>
        </div>

        <div class="planes-readout" id="plane-details" aria-live="polite">
          <span class="readout-code">{{ activePlane.code }}</span>
          <h3 :key="activePlane.id" class="readout-title">{{ activePlane.title }}</h3>
          <p class="readout-tech">{{ activePlane.subtitle }}</p>
          <p class="readout-thesis">{{ activePlane.thesis }}</p>

          <div class="readout-block">
            <span class="rb-label">{{ content.guaranteesLabel }}</span>
            <ul class="rb-list">
              <li v-for="item in activePlane.guarantees" :key="item">
                <Check :size="15" aria-hidden="true" />
                <span>{{ item }}</span>
              </li>
            </ul>
          </div>

          <div class="readout-boundary">
            <span class="rb-label rb-label-boundary">{{ content.boundaryLabel }}</span>
            <p>{{ activePlane.boundary }}</p>
          </div>

          <div class="readout-links">
            <a :href="withBase('/architecture/overview')" class="fs-pill fs-pill-glass readout-link">
              <span>{{ content.overviewCta }}</span>
              <span class="vpi-arrow-right" aria-hidden="true" />
            </a>
            <a :href="withBase('/architecture/deployment')" class="readout-text-link">
              {{ content.deploymentCta }} →
            </a>
          </div>
        </div>
      </div>

      <!-- Canonical Data Placement Ledger -->
      <details class="placement-ledger">
        <summary>{{ content.placementTitle }}<ChevronDown :size="18" aria-hidden="true" /></summary>
        <div class="pl-header">
          <span class="pl-col">{{ content.onChainCol }}</span>
          <span class="pl-col">{{ content.offChainCol }}</span>
        </div>
        <div v-for="row in content.placementRows" :key="row.onChain" class="pl-row">
          <span class="pl-cell-on">{{ row.onChain }}</span>
          <span class="pl-cell-off">{{ row.offChain }}</span>
        </div>
        <p class="axiom-quote">{{ content.axiom }}</p>
      </details>
    </div>
  </section>
</template>

<style scoped>
.planes-chapter {
  background: var(--fs-void);
  border-block: 1px solid var(--fs-hairline);
}
.planes-head {
  display: grid;
  grid-template-columns: 1.15fr 1fr;
  align-items: end;
  gap: 12px 7%;
  margin-bottom: clamp(34px, 4.2vw, 66px);
}
.planes-head h2 { margin: 0; }
.planes-head .fs-lead { max-width: 440px; }
.planes-stage {
  display: grid;
  grid-template-columns: minmax(0, 1.15fr) minmax(0, 1fr);
  gap: 7%;
  align-items: center;
  margin-bottom: 42px;
}

/* Use flat, contiguous hit areas over the projected plates. */
.isometric-arena {
  --transit: 1.7s;
  --cycle: calc(3 * var(--transit));
  position: relative;
  width: min(100%, 562px);
  margin: auto;
  aspect-ratio: 1.14;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  grid-template-rows: repeat(3, 1fr);
  padding-block: 5%;
  isolation: isolate;
}
.isometric-arena::before {
  content: '';
  position: absolute;
  inset: -12%;
  background-image: radial-gradient(circle, var(--fs-hairline-strong) .8px, transparent 1px);
  background-size: 16px 16px;
  mask-image: radial-gradient(ellipse at 56% 50%, black 24%, transparent 68%);
}
/* At 45°, the four edge midpoints align on two vertical lines.
   Spanning the three grid rows keeps the links aligned at any height. */
.iso-beam {
  position: absolute;
  grid-area: 1 / 1 / -1 / -1;
  inset: calc(100% / 6) 22% calc(100% / 6) 42%;
  display: grid;
  grid-template-rows: 1fr 1fr;
  border-inline: 1px dashed var(--fs-hairline-strong);
  pointer-events: none;
}
.iso-beam span {
  margin-inline: -2px;
  height: 16%;
  border-inline: 3px solid var(--fs-orange);
  opacity: 0;
  animation: relay var(--cycle) linear infinite;
}
.iso-beam span:last-child { animation-delay: var(--transit); }
.iso-slab {
  position: relative;
  display: flex;
  align-items: center;
  text-align: left;
  color: var(--fs-silver);
  --color: var(--fs-muted);
}
.iso-slab:nth-of-type(1) { z-index: 3; --stagger: 40%; --signal-delay: 0s; }
.iso-slab:nth-of-type(2) { z-index: 2; --stagger: 0%; --signal-delay: var(--transit); }
.iso-slab:nth-of-type(3) { z-index: 1; --stagger: -40%; --signal-delay: calc(2 * var(--transit)); }
.slab-label {
  position: relative;
  font-weight: 500;
  font-size: clamp(.84rem, 1.22vw, 1.04rem);
  line-height: 1.35;
  transition: color .22s;
}
.slab-index {
  display: flex;
  gap: 10px;
  align-items: center;
  color: var(--color);
  font: .74rem/1.65 var(--vp-font-family-mono);
}
.slab-index::after {
  content: '';
  height: 1px;
  flex: 1;
  background: currentColor;
  opacity: .45;
}
.slab-art {
  position: absolute;
  width: 51%;
  aspect-ratio: 1;
  left: 60%;
  top: 50%;
  pointer-events: none;
  translate: -50% -50%;
}
.slab-face {
  display: grid;
  place-items: center;
  position: absolute;
  inset: 0;
  border: 1px solid #667566;
  border-radius: 5%;
  color: #405144;
  box-shadow: 5px 5px 0 #adbdac, 6px 6px 0 #667566, 12px 12px 24px rgb(28 33 31 / 12%);
  background:
    linear-gradient(90deg, var(--fs-hairline) 1px, transparent 1px) 0 0 / 8.3333% 8.3333%,
    linear-gradient(var(--fs-hairline) 1px, transparent 1px) 0 0 / 8.3333% 8.3333%,
    #dce4d7;
  transform: rotateX(61deg) rotateZ(-45deg);
  transition: transform .6s cubic-bezier(.2,.78,.22,1), box-shadow .45s, border-color .4s,
    background-color .4s, color .4s;
}
.slab-face::before, .slab-face::after {
  content: '';
  position: absolute;
  inset: 7%;
  border-radius: 5%;
  border: 1px solid currentColor;
  opacity: .32;
}
.slab-face::after {
  inset: 21%;
  border-style: dashed;
  opacity: .48;
}
.circuit {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  stroke: currentColor;
  stroke-width: .75;
  stroke-linejoin: round;
}
.circuit path { opacity: .4; }
.circuit .signal {
  opacity: 0;
  stroke: var(--fs-orange);
  stroke-linecap: round;
  stroke-width: 1.8;
  stroke-dasharray: 14 110;
  animation: conduct var(--cycle) linear var(--signal-delay) infinite;
}
.iso-slab[aria-pressed=true] .signal { stroke: var(--fs-paper); }
/* Spend the first quarter of each cycle on a face, then cross the gap
   to the next layer. Its own signal starts one third of a cycle later. */
@keyframes conduct {
  0% { stroke-dashoffset: 14; opacity: 0; }
  2%, 24% { opacity: 1; }
  26%, 100% { stroke-dashoffset: -100; opacity: 0; }
}
@keyframes relay {
  0%, 24% { transform: translateY(100%); opacity: 0; }
  27%, 32% { opacity: 1; }
  35%, 100% { transform: translateY(450%); opacity: 0; }
}
.chip {
  position: relative;
  z-index: 1;
  width: 32%;
  aspect-ratio: 1;
  display: grid;
  place-items: center;
  border: 1px solid currentColor;
  border-radius: 18%;
  color: var(--fs-ink);
  background: var(--fs-paper);
  box-shadow: 3px 3px 0 #adbdac, 4px 4px 0 #667566;
  transition: color .35s, box-shadow .4s;
}
.chip::before {
  content: '';
  position: absolute;
  inset: -1px;
  border: 2px solid var(--fs-orange);
  border-radius: inherit;
  opacity: 0;
  animation: receive var(--cycle) ease-out var(--signal-delay) infinite;
}
.iso-slab[aria-pressed=true] .chip::before { border-color: var(--fs-paper); }
@keyframes receive {
  0%, 10% { transform: scale(1); opacity: 0; }
  12% { opacity: .9; }
  23%, 100% { transform: scale(1.48); opacity: 0; }
}
.chip svg { width: 55%; height: 55%; }
.iso-slab:hover, .iso-slab[aria-pressed=true] { color: var(--fs-ink); --color: var(--fs-accent); }
.iso-slab[aria-pressed=true] .slab-label { font-weight: 650; }
.iso-slab:hover .slab-face { transform: translateY(-4%) rotateX(58deg) rotateZ(-45deg); }
.iso-slab[aria-pressed=true] .slab-face {
  transform: translateY(-3%) rotateX(58deg) rotateZ(-45deg) scale(1.05);
  color: var(--fs-paper);
  border-color: var(--fs-accent);
  background-color: var(--fs-orange);
  box-shadow: 6px 6px 0 var(--fs-accent), 12px 12px 24px rgb(28 33 31 / 14%);
}
.iso-slab[aria-pressed=true] .chip {
  color: var(--fs-accent);
  box-shadow: 4px 4px 0 var(--fs-accent);
}
@supports (animation-timeline: view()) {
  @media (prefers-reduced-motion: no-preference) {
    .isometric-arena { view-timeline: --assembly; }
    .slab-art {
      animation: separate linear both;
      animation-timeline: --assembly;
      animation-range: entry 0% entry 94%;
    }
  }
}
@keyframes separate {
  from { transform: translateY(var(--stagger)); }
  to { transform: none; }
}
.readout-tech {
  font: .78rem/1.6 var(--vp-font-family-mono);
  color: var(--fs-muted);
  margin: -2px 0 16px;
}
.readout-code {
  display: block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  letter-spacing: 0.1em;
  color: var(--fs-accent);
  margin-bottom: 10px;
}

.readout-title {
  animation: fs-appear .32s ease-out;
  font-family: var(--fs-display);
  font-size: clamp(1.6rem, 2.6vw, 2.2rem);
  font-weight: 500;
  letter-spacing: -0.03em;
  color: var(--fs-ink);
  margin-bottom: 14px;
}

.readout-thesis {
  margin: 0 0 28px;
  font-size: 1rem;
  line-height: 1.65;
  color: var(--fs-silver);
}

.readout-block {
  margin-bottom: 24px;
}

.rb-label {
  display: block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  letter-spacing: 0.1em;
  color: var(--fs-muted);
  margin-bottom: 10px;
}

.rb-label-boundary {
  color: var(--fs-accent);
}

.rb-list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: grid;
  gap: 10px;
}

.rb-list li {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  font-size: 0.92rem;
  line-height: 1.5;
  color: var(--fs-ink);
}

.rb-list li svg {
  flex-shrink: 0;
  margin-top: 3px;
  color: var(--fs-ok);
}

.readout-boundary {
  border-top: 1px solid var(--fs-hairline);
  padding-top: 18px;
  margin-bottom: 28px;
}

.readout-boundary p {
  margin: 0;
  font-size: 0.92rem;
  line-height: 1.55;
  color: var(--fs-silver);
}

.readout-links {
  display: flex;
  align-items: center;
  gap: 20px;
  flex-wrap: wrap;
}

.readout-link {
  height: 38px;
  padding: 0 18px;
  font-size: 0.84rem;
}

.readout-text-link {
  font-size: 0.86rem;
  color: var(--fs-silver);
  transition: color 0.16s ease;
}

.readout-text-link:hover {
  color: var(--fs-accent);
}

/* Canonical Placement Ledger */
.placement-ledger {
  border-block: 1px solid var(--fs-hairline-strong);
}
summary {
  padding: 20px 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  cursor: pointer;
  font-weight: 500;
}
summary::-webkit-details-marker { display: none; }
summary:hover, details[open] summary { color: var(--fs-accent); }
summary svg { transition: transform .25s; }
details[open] summary svg { transform: rotate(180deg); }
.pl-header, .pl-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 24px;
  padding: 14px 0;
  border-top: 1px solid var(--fs-hairline);
  align-items: baseline;
  font-size: .92rem;
  color: var(--fs-silver);
  overflow-wrap: anywhere;
}
.pl-col { font-size: .86rem; color: var(--fs-ink); }
.axiom-quote { color: var(--fs-muted); margin: 8px 0 24px; font-size: .87rem; }
@media (max-width: 960px) {
  .planes-head, .planes-stage { grid-template-columns: minmax(0, 1fr); }
  .planes-stage { gap: 28px; }
  .isometric-arena { width: min(100%, 460px); padding-block: 20px; }
}
@media (max-width: 480px) {
  .slab-label { font-size: clamp(.71rem, 3.2vw, .84rem); }
  .slab-label:lang(zh) { font-size: .89rem; }
  .slab-index { font-size: .68rem; }
  .pl-header, .pl-row { gap: 16px; font-size: .86rem; }
  .readout-links { gap: 12px; }
}
</style>
