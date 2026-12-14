<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { useSiteLang } from '../composables/useSiteLang'
import { SITE_CONTENT } from '../data/siteContent'
import { ShieldCheck, Network, Radio, Info } from '@lucide/vue'
import SignalField from './SignalField.vue'
import FractalLogo from './FractalLogo.vue'

const { lang } = useSiteLang()
const content = computed(() => SITE_CONTENT[lang.value].appShowcase)

const icons = { intent: ShieldCheck, org: Network, mesh: Radio }
const activeTab = ref<'intent' | 'org' | 'mesh'>('intent')
const signState = ref<'idle' | 'verifying' | 'verified'>('idle')
const verifiedStep = ref(-1)
const timers: number[] = []

function clearTimers() {
  while (timers.length) {
    const id = timers.pop()
    if (id !== undefined && typeof window !== 'undefined') {
      window.clearTimeout(id)
    }
  }
}

function triggerVerifySequence() {
  if (signState.value === 'verifying' || typeof window === 'undefined') return
  clearTimers()
  signState.value = 'verifying'
  verifiedStep.value = 0

  timers.push(
    window.setTimeout(() => {
      verifiedStep.value = 1
    }, 520),
  )
  timers.push(
    window.setTimeout(() => {
      verifiedStep.value = 2
    }, 1040),
  )
  timers.push(
    window.setTimeout(() => {
      signState.value = 'verified'
    }, 1460),
  )
}

onUnmounted(() => {
  clearTimers()
})
</script>

<template>
  <section class="showcase-chapter" id="demo" tabindex="-1" aria-labelledby="demo-title">
    <SignalField class="demo-field" />
    <div class="fs-container">
      <div class="showcase-head">
        <div>
          <span class="fs-eyebrow">{{ content.eyebrow }}</span>
          <h2 id="demo-title" class="fs-display-title">{{ content.title }}</h2>
        </div>
        <p class="fs-lead">{{ content.subtitle }}</p>
      </div>

      <!-- Product demo in the app's dark theme -->
      <div class="studio-stage">
        <div class="macos-window fs-inverse">
          <!-- Window Titlebar -->
          <div class="win-titlebar">
            <div class="traffic-lights" aria-hidden="true">
              <span></span><span></span><span></span>
            </div>
            <div class="win-title">
              <FractalLogo :size="18" inverse />
              <span>{{ content.windowTitle }}</span>
            </div>
            <div class="win-network-pill">
              <span>{{ content.demoLabel }}</span>
            </div>
          </div>

          <!-- App Workspace Grid -->
          <div class="win-workspace">
            <div class="win-sidebar" role="group" :aria-label="content.windowTitle">
              <button
                v-for="tab in content.tabs"
                :key="tab.id"
                type="button"
                class="side-item"
                :class="{ active: activeTab === tab.id }"
                :aria-pressed="activeTab === tab.id"
                @click="activeTab = tab.id"
              >
                <component :is="icons[tab.id]" class="side-icon" :size="16" :stroke-width="1.65" aria-hidden="true" />
                <span>{{ tab.label }}</span>
              </button>
            </div>

            <!-- Main Content Pane -->
            <div :key="activeTab" class="win-main">
              <!-- Tab 1: DeviceVault & Signed Intent -->
              <div v-if="activeTab === 'intent'" class="intent-sheet">
                <div class="sheet-top">
                  <div>
                    <span class="sheet-kicker">{{ content.intentView.orgLabel }} · SULABS</span>
                    <h3>{{ content.intentView.title }}</h3>
                  </div>
                  <span class="sheet-host">{{ content.intentView.hostLabel }}: mac-studio-01</span>
                </div>

                <div class="sheet-actions" aria-live="polite">
                  <button
                    type="button"
                    class="fs-pill fs-pill-white sheet-btn"
                    :disabled="signState === 'verifying'"
                    @click="triggerVerifySequence"
                  >
                    <span v-if="signState === 'idle'">{{ content.intentView.signBtn }}</span>
                    <span v-else-if="signState === 'verifying'">{{ content.intentView.verifyingBtn }}</span>
                    <span v-else>{{ content.intentView.verifiedBtn }} · {{ content.intentView.resetBtn }}</span>
                  </button>
                </div>

                <div class="sheet-trace">
                  <div
                    v-for="(step, idx) in content.intentView.steps"
                    :key="step.label"
                    class="trace-row"
                    :class="{
                      active: signState === 'verifying' && verifiedStep === idx,
                      done: signState === 'verified' || (signState === 'verifying' && verifiedStep > idx),
                    }"
                  >
                    <span class="trace-mark" aria-hidden="true">
                      <svg v-if="signState === 'verified' || (signState === 'verifying' && verifiedStep > idx)" width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8">
                        <path d="M3.5 8.5l3 3 6-6.5" pathLength="1" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                      <span v-else class="trace-circle"></span>
                    </span>
                    <span class="trace-label">{{ step.label }}</span>
                    <span class="trace-detail">{{ step.detail }}</span>
                  </div>
                </div>

                <div class="sheet-specs">
                  <div class="spec-row">
                    <span>{{ content.intentView.capabilityLabel }}</span>
                    <code>{{ content.intentView.capabilityValue }}</code>
                  </div>
                  <div class="spec-row">
                    <span>{{ content.intentView.budgetLabel }}</span>
                    <span>{{ content.intentView.budgetValue }}</span>
                  </div>
                  <div class="spec-row">
                    <span>{{ content.intentView.stopLabel }}</span>
                    <span>{{ content.intentView.stopValue }}</span>
                  </div>
                  <div class="spec-row">
                    <span>{{ content.intentView.vaultLabel }}</span>
                    <span class="spec-ok">{{ content.intentView.vaultValue }}</span>
                  </div>
                </div>
              </div>

              <!-- Sample organization -->
              <div v-else-if="activeTab === 'org'" class="org-pane">
                <div class="pane-head">
                  <h3>{{ content.orgView.title }}</h3>
                  <p>{{ content.orgView.subtitle }}</p>
                </div>

                <div class="org-tree">
                  <div class="tree-node tree-root">
                    <div class="node-badge">L2 · ORG</div>
                    <div>
                      <strong>{{ content.orgView.rootName }}</strong>
                      <span>{{ content.orgView.rootMeta }}</span>
                    </div>
                  </div>

                  <div class="tree-branch">
                    <div class="tree-node tree-child">
                      <div class="node-badge">L2 · SUB-ORG</div>
                      <div>
                        <strong>{{ content.orgView.childName }}</strong>
                        <span>{{ content.orgView.childMeta }}</span>
                      </div>
                    </div>

                    <div class="tree-agents">
                      <div v-for="(ag, idx) in content.orgView.agents" :key="ag.name" class="agent-row" :style="{ '--order': idx }">
                        <div class="ag-name">
                          <span class="ag-dot" aria-hidden="true"></span>
                          <strong>{{ ag.name }}</strong>
                        </div>
                        <span class="ag-runtime">{{ ag.runtime }}</span>
                        <span class="ag-status">{{ ag.status }}</span>
                      </div>
                    </div>
                  </div>
                </div>
              </div>

              <!-- Tab 3: Host & Channel Mesh -->
              <div v-else class="mesh-pane">
                <div class="pane-head">
                  <h3>{{ content.meshView.title }}</h3>
                  <p>{{ content.meshView.subtitle }}</p>
                </div>

                <div class="mesh-channels-row">
                  <span class="mesh-sublabel">{{ content.meshView.channelsLabel }}</span>
                  <div class="mesh-ch-list">
                    <span v-for="ch in content.meshView.channels" :key="ch" class="ch-item">{{ ch }}</span>
                  </div>
                </div>

                <div class="mesh-gateway-line">
                  <span>{{ content.meshView.gatewayLabel }}</span>
                </div>

                <div class="mesh-runtimes-table">
                  <div v-for="(rt, idx) in content.meshView.runtimes" :key="rt.id" class="rt-row" :style="{ '--order': idx }">
                    <strong>{{ rt.name }}</strong>
                    <span class="rt-transport">{{ rt.transport }}</span>
                    <span class="rt-stop">{{ rt.stop }}</span>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
      <p class="demo-note">
        <Info :size="14" aria-hidden="true" />
        {{ lang === 'zh' ? '演示使用示例数据，不会实际签名或发送交易。' : 'This simulation uses sample data. It never signs or sends a transaction.' }}
      </p>
    </div>
  </section>
</template>

<style scoped>
.showcase-chapter {
  position: relative;
  isolation: isolate;
  overflow: clip;
  background: var(--fs-void);
}
.showcase-chapter .demo-field {
  top: 23%;
  height: 65%;
  opacity: .6;
  z-index: -1;
}
.showcase-head {
  display: grid;
  grid-template-columns: 1.05fr 1fr;
  align-items: end;
  gap: 18px 7%;
  max-width: 1020px;
  margin: 0 auto 44px;
}
.showcase-head h2 { margin-bottom: 0; }
.studio-stage {
  position: relative;
  max-width: 1020px;
  margin: 0 auto;
}
.demo-note {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin: 24px 0 0;
  font-size: .8rem;
  color: var(--fs-muted);
}
.demo-note svg { flex-shrink: 0; }
@supports (animation-timeline: view()) {
  @media (min-width: 861px) and (prefers-reduced-motion: no-preference) {
    .studio-stage {
      animation: open-window linear both;
      animation-timeline: view();
      animation-range: entry 0% entry 60%;
      transform-origin: center top;
    }
  }
}
@keyframes open-window {
  from { transform: perspective(1400px) rotateX(11deg) scale(.91); }
  to { transform: perspective(1400px) rotateX(0) scale(1); }
}
@media (max-width: 860px) {
  .showcase-head { grid-template-columns: minmax(0, 1fr); margin-bottom: 28px; }
  .demo-note { justify-content: start; align-items: baseline; }
}
.macos-window {
  position: relative;
  z-index: 1;
  border-radius: 14px;
  background: var(--fs-void);
  color: var(--fs-ink);
  border: 1px solid var(--fs-hairline-strong);
  box-shadow: 0 18px 36px -18px rgb(28 33 31 / 28%);
  overflow: hidden;
}

.win-titlebar {
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  gap: 12px;
  height: 44px;
  padding: 0 18px;
  background: var(--fs-obsidian);
  border-bottom: 1px solid var(--fs-hairline);
}

.traffic-lights {
  display: inline-flex;
  gap: 7px;
}

.traffic-lights span {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: var(--fs-specular);
}
.traffic-lights span:first-child { background: var(--fs-orange); }
.traffic-lights span:last-child { background: var(--fs-ok); }

.win-title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 0.78rem;
  font-weight: 500;
  color: var(--fs-silver);
  min-width: 0;
  max-width: 100%;
}

.win-title :is(svg, img) {
  flex-shrink: 0;
}

.win-title span {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.win-network-pill {
  justify-self: end;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  color: var(--fs-silver);
}

.win-workspace {
  display: grid;
  grid-template-columns: 190px minmax(0, 1fr);
  min-height: 440px;
}

.win-sidebar {
  border-right: 1px solid var(--fs-hairline);
  background: var(--fs-obsidian);
  padding: 18px 12px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.side-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 12px;
  border-radius: 8px;
  border: 0;
  background: transparent;
  color: var(--fs-muted);
  font-size: 0.83rem;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.side-item:hover {
  color: var(--fs-ink);
  background: var(--fs-glass-hover);
}

.side-item.active {
  background: var(--fs-accent-soft);
  color: var(--fs-accent);
}

.win-main {
  padding: 26px 32px;
  min-width: 0;
  animation: fs-appear .36s ease-out;
  display: flex;
  flex-direction: column;
  justify-content: center;
}

/* Tab 1: Intent Sheet */
.sheet-top {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 16px;
  flex-wrap: wrap;
  padding-bottom: 20px;
  border-bottom: 1px solid var(--fs-hairline);
  margin-bottom: 20px;
}

.sheet-kicker {
  display: block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  letter-spacing: 0.1em;
  color: var(--fs-muted);
  margin-bottom: 6px;
}

.sheet-top h3 {
  font-size: 1.25rem;
  font-weight: 500;
  color: var(--fs-ink);
}

.sheet-host {
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  color: var(--fs-silver);
}

.sheet-specs {
  display: grid;
  gap: 10px;
  margin-top: 22px;
}

.spec-row {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: 16px;
  flex-wrap: wrap;
  font-size: 0.84rem;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--fs-hairline);
}

.spec-row > span:first-child {
  color: var(--fs-muted);
}

.spec-row code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.78rem;
  color: var(--fs-accent);
  background: transparent;
}

.spec-ok {
  color: var(--fs-ok);
  font-size: 0.82rem;
}

.sheet-trace {
  display: grid;
  gap: 8px;
  padding: 14px 16px;
  border-radius: 12px;
  background: var(--fs-obsidian);
  border: 1px solid var(--fs-hairline);
}

.trace-row {
  display: grid;
  grid-template-columns: 18px 180px minmax(0, 1fr);
  align-items: center;
  gap: 10px;
  font-size: 0.8rem;
  color: var(--fs-muted);
  transition: color 0.2s ease;
}

.trace-row.active {
  color: var(--fs-accent);
  position: relative;
  isolation: isolate;
}

/* Follow the simulated checks, one sweep per step. */
.trace-row.active::before {
  content: '';
  position: absolute;
  z-index: -1;
  inset: -3px -6px;
  border-radius: 5px;
  background: linear-gradient(90deg, var(--fs-accent-soft), transparent);
  transform-origin: left;
  animation: spread-check .4s cubic-bezier(.22,.8,.36,1);
}

@keyframes spread-check {
  from { transform: scaleX(0); }
}

.trace-row.done {
  color: var(--fs-ink);
}

.trace-mark {
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--fs-ok);
}

.trace-circle {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
  opacity: 0.55;
}

.active .trace-circle {
  color: var(--fs-accent);
  opacity: 1;
  animation: check-pulse .4s ease-out;
}

@keyframes check-pulse {
  from { box-shadow: 0 0 0 0 currentColor; }
  to { box-shadow: 0 0 0 6px transparent; }
}

.trace-mark path {
  stroke-dasharray: 1;
  animation: draw-check .24s ease-out;
}

@keyframes draw-check {
  from { stroke-dashoffset: 1; }
}

.trace-label {
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
}

.trace-detail {
  font-size: 0.78rem;
  color: var(--fs-silver);
}

.sheet-actions {
  margin-bottom: 18px;
  display: flex;
  align-items: center;
}

.sheet-btn {
  min-height: 44px;
  padding: 0 18px;
  font-size: 0.84rem;
  color: var(--fs-dark);
  background: var(--fs-ok);
}

.sheet-btn:hover { background: var(--fs-paper); }

.sheet-btn:disabled {
  opacity: 0.7;
  cursor: wait;
}

/* Tab 2 & 3 Shared Pane Header */
.pane-head {
  margin-bottom: 22px;
}

.pane-head h3 {
  font-size: 1.2rem;
  font-weight: 500;
  color: var(--fs-ink);
  margin-bottom: 4px;
}

.pane-head p {
  margin: 0;
  font-size: 0.86rem;
  color: var(--fs-silver);
}

/* Tab 2: Org Tree */
.org-tree {
  display: grid;
  gap: 16px;
}

.tree-node {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 14px 16px;
  border-radius: 12px;
  background: var(--fs-obsidian);
  border: 1px solid var(--fs-hairline);
}

.tree-node strong {
  display: block;
  font-size: 0.96rem;
  color: var(--fs-ink);
  font-weight: 500;
}

.tree-node span {
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  color: var(--fs-silver);
}

.node-badge {
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  color: var(--fs-accent);
  padding: 4px 8px;
  border-radius: 6px;
  background: var(--fs-accent-soft);
  flex-shrink: 0;
}

.tree-branch {
  position: relative;
  margin-left: 22px;
  padding-left: 20px;
  border-left: 1px solid var(--fs-hairline-strong);
  display: grid;
  gap: 12px;
}

.tree-branch::before {
  content: '';
  position: absolute;
  inset: 0 auto 0 -1px;
  width: 1px;
  opacity: 0;
  background: var(--fs-accent);
  transform-origin: top;
  animation: connect-agents .58s ease-out both;
}

@keyframes connect-agents {
  from { transform: scaleY(0); opacity: .9; }
  65% { opacity: .9; }
  to { transform: scaleY(1); opacity: 0; }
}

.agent-row, .rt-row {
  animation: fs-appear .32s cubic-bezier(.22,.8,.36,1) backwards;
  animation-delay: calc(80ms + var(--order) * 42ms);
}

.tree-agents {
  display: grid;
  border-top: 1px solid var(--fs-hairline);
}

.agent-row {
  display: grid;
  grid-template-columns: 160px minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
  padding: 11px 4px;
  border-bottom: 1px solid var(--fs-hairline);
}

.ag-name {
  display: flex;
  align-items: center;
  gap: 8px;
}

.ag-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--fs-ok);
}

.ag-name strong {
  font-size: 0.88rem;
  font-weight: 500;
  color: var(--fs-ink);
}

.ag-runtime {
  font-family: var(--vp-font-family-mono);
  font-size: 0.75rem;
  color: var(--fs-muted);
}

.ag-status {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  color: var(--fs-ok);
}

/* Tab 3: Mesh */
.mesh-channels-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.mesh-sublabel {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  color: var(--fs-muted);
}

.mesh-ch-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.ch-item {
  font-size: 0.76rem;
  color: var(--fs-silver);
  padding: 3px 9px;
  border-radius: 999px;
  border: 1px solid var(--fs-hairline);
}

.mesh-gateway-line {
  padding: 9px 14px;
  border-radius: 9px;
  background: var(--fs-accent-soft);
  border: 1px solid var(--fs-hairline);
  font-family: var(--vp-font-family-mono);
  font-size: 0.75rem;
  color: var(--fs-accent);
  margin-bottom: 14px;
}

.mesh-runtimes-table {
  border-top: 1px solid var(--fs-hairline);
}

.rt-row {
  width: 100%;
  display: grid;
  grid-template-columns: 165px minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
  padding: 10px 8px;
  border: 0;
  border-bottom: 1px solid var(--fs-hairline);
  background: transparent;
  text-align: left;
}
.rt-row strong {
  font-size: 0.85rem;
  font-weight: 500;
  color: var(--fs-ink);
}

.rt-transport {
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  color: var(--fs-silver);
}

.rt-stop {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  color: var(--fs-muted);
}

@media (max-width: 860px) {
  .win-workspace {
    grid-template-columns: minmax(0, 1fr);
  }
  .win-sidebar {
    flex-direction: row;
    overflow-x: auto;
    border-right: 0;
    border-bottom: 1px solid var(--fs-hairline);
    padding: 10px 12px;
  }
  .side-item {
    white-space: nowrap;
  }
  .win-main {
    padding: 22px 18px;
  }
  .trace-row {
    grid-template-columns: 16px minmax(0, 1fr);
    gap: 4px 10px;
  }
  .trace-detail {
    grid-column: 2;
  }
  .agent-row,
  .rt-row {
    grid-template-columns: 1fr;
    gap: 4px;
  }
}

@media (max-width: 540px) {
  .showcase-head .fs-eyebrow { margin-bottom: 10px; }
  .win-titlebar {
    grid-template-columns: minmax(0, 1fr) auto;
    padding-inline: 12px;
  }
  .traffic-lights, .side-icon { display: none; }
  .win-sidebar { padding: 6px; }
  .side-item { flex: 1; font-size: .77rem; justify-content: center; padding: 10px 4px; }
  .win-main { padding: 18px 14px; overflow-wrap: anywhere; }
  .spec-row, .sheet-top { gap: 4px; }
  .spec-row { flex-direction: column; }
  .sheet-trace { padding: 10px; }
  .trace-row { line-height: 1.45; }
  .sheet-btn { white-space: normal; width: 100%; height: auto; }
  .tree-branch { padding-left: 8px; }
  .tree-node { flex-wrap: wrap; }
  .tree-agents { padding-left: 4px; }
}
</style>
