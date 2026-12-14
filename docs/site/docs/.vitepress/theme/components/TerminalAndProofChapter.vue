<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { Check, Copy } from '@lucide/vue'
import { withBase } from 'vitepress'
import { useSiteLang } from '../composables/useSiteLang'
import { SITE_CONTENT } from '../data/siteContent'

interface CodeToken {
  text: string
  kind?: 'comment' | 'string' | 'keyword' | 'cmd' | 'key' | 'type' | 'flag' | 'num'
}

const { lang } = useSiteLang()
const content = computed(() => SITE_CONTENT[lang.value].terminalAndProof)

const activeTabId = ref('skills')
const copied = ref('')
const manual = ref('')
let resetTimer: number | undefined
let request = 0

function clearFeedback() {
  request++
  window.clearTimeout(resetTimer)
  copied.value = manual.value = ''
}

watch([activeTabId, lang], clearFeedback)
onUnmounted(clearFeedback)

const currentTab = computed(
  () => content.value.tabs.find((t) => t.id === activeTabId.value) || content.value.tabs[0],
)

const BASH_CMDS = new Set(['npx', 'python3', 'skills', 'add'])
const TS_KEYWORDS = new Set(['import', 'from', 'const', 'if', 'null'])

function tokenizeWords(segment: string, codeLang: string, allowCmd: boolean): CodeToken[] {
  const out: CodeToken[] = []
  const re = /(--[A-Za-z0-9-]+|[A-Za-z_][A-Za-z0-9_]*|\d+)/g
  let lastIdx = 0
  let firstWordSeen = false
  let m: RegExpExecArray | null

  while ((m = re.exec(segment)) !== null) {
    if (m.index > lastIdx) out.push({ text: segment.slice(lastIdx, m.index) })
    const word = m[0]
    let kind: CodeToken['kind']

    if (codeLang === 'bash') {
      if (word.startsWith('--')) kind = 'flag'
      else if (!firstWordSeen && BASH_CMDS.has(word)) kind = 'cmd'
      else if (BASH_CMDS.has(word) && (word === 'skills' || word === 'add')) kind = 'cmd'
      else if (/^\d+$/.test(word)) kind = 'num'
      if (!word.startsWith('-')) firstWordSeen = true
    } else if (codeLang === 'typescript') {
      if (TS_KEYWORDS.has(word)) kind = 'keyword'
      else if (/^[A-Z][A-Za-z0-9]+$/.test(word)) kind = 'type'
      else if (/^\d+$/.test(word)) kind = 'num'
    } else if (codeLang === 'yaml') {
      if (word === 'true' || word === 'false' || /^\d+$/.test(word)) kind = 'num'
      else if (allowCmd && word === 'version') kind = 'key'
    }

    out.push(kind ? { text: word, kind } : { text: word })
    lastIdx = m.index + word.length
  }

  if (lastIdx < segment.length) out.push({ text: segment.slice(lastIdx) })
  return out
}

function tokenizeLine(line: string, codeLang: string): CodeToken[] {
  if (!line) return [{ text: ' ' }]
  const tokens: CodeToken[] = []
  let rest = line
  let isLineStart = true

  if (codeLang === 'yaml') {
    const keyMatch = /^(\s*(?:-\s+)?)([A-Za-z0-9_-]+)(:)/.exec(rest)
    if (keyMatch) {
      if (keyMatch[1]) tokens.push({ text: keyMatch[1] })
      tokens.push({ text: keyMatch[2], kind: 'key' })
      tokens.push({ text: keyMatch[3] })
      rest = rest.slice(keyMatch[0].length)
      isLineStart = false
    }
  }

  let i = 0
  let buf = ''
  const flushBuf = () => {
    if (!buf) return
    tokens.push(...tokenizeWords(buf, codeLang, isLineStart))
    buf = ''
    isLineStart = false
  }

  while (i < rest.length) {
    const ch = rest[i]
    if ((codeLang === 'bash' || codeLang === 'yaml') && ch === '#') {
      flushBuf()
      tokens.push({ text: rest.slice(i), kind: 'comment' })
      break
    }
    if (codeLang === 'typescript' && ch === '/' && rest[i + 1] === '/') {
      flushBuf()
      tokens.push({ text: rest.slice(i), kind: 'comment' })
      break
    }
    if (ch === "'" || ch === '"') {
      flushBuf()
      const quote = ch
      let end = i + 1
      while (end < rest.length && rest[end] !== quote) {
        if (rest[end] === '\\' && end + 1 < rest.length) end += 2
        else end += 1
      }
      if (end < rest.length) end += 1
      tokens.push({ text: rest.slice(i, end), kind: 'string' })
      i = end
      continue
    }
    buf += ch
    i += 1
  }

  flushBuf()
  return tokens.length > 0 ? tokens : [{ text: ' ' }]
}

const highlightedLines = computed(() =>
  currentTab.value.code.split('\n').map((line) => tokenizeLine(line, currentTab.value.lang)),
)

function shortenAddress(addr: string) {
  return addr.length <= 24 ? addr : `${addr.slice(0, 12)}…${addr.slice(-8)}`
}

async function copy(text: string) {
  clearFeedback()
  const id = request
  try {
    await navigator.clipboard.writeText(text)
    if (id !== request) return
    copied.value = text
    resetTimer = window.setTimeout(clearFeedback, 2000)
  } catch {
    // Keep the full text selectable on non-secure origins or when permission is denied.
    if (id === request) manual.value = text
  }
}
</script>

<template>
  <section class="term-proof-chapter">
    <div class="fs-container">
      <!-- Part A: Studio Developer Terminal -->
      <div class="term-block">
        <div class="block-head">
          <span class="fs-eyebrow">{{ content.termEyebrow }}</span>
          <h2 class="fs-display-title">{{ currentTab.title }}</h2>
          <p class="fs-lead">{{ currentTab.subtitle }}</p>
        </div>

        <div class="studio-terminal fs-inverse">
          <div class="term-bar">
            <div class="term-tabs" role="group" :aria-label="content.termEyebrow">
              <button
                v-for="tab in content.tabs"
                :key="tab.id"
                type="button"
                class="term-tab"
                :class="{ active: activeTabId === tab.id }"
                :aria-pressed="activeTabId === tab.id"
                @click="activeTabId = tab.id"
              >
                {{ tab.label }}
              </button>
            </div>
          </div>

          <label v-if="manual === currentTab.code" class="manual-copy" role="status">
            {{ content.manualLabel }}
            <textarea readonly :value="manual" @focus="($event.target as HTMLTextAreaElement).select()" />
          </label>
          <div class="term-meta">
            <span>{{ currentTab.filename }}</span>
            <button
              type="button"
              class="term-copy"
              :class="{ copied: copied === currentTab.code }"
              aria-live="polite"
              @click="copy(currentTab.code)"
            >
              <Check v-if="copied === currentTab.code" :size="14" />
              <Copy v-else :size="14" />
              {{ copied === currentTab.code ? content.copiedLabel : content.copyLabel }}
            </button>
          </div>

          <div :key="currentTab.id" class="term-body" tabindex="0" :aria-label="currentTab.filename" role="region">
            <pre class="term-pre"><code><span
              v-for="(lineTokens, idx) in highlightedLines"
              :key="idx"
              class="code-line"
              :style="{ animationDelay: Math.min(idx, 8) * 20 + 'ms' }"
            ><span class="line-no" aria-hidden="true">{{ idx + 1 }}</span><span class="line-body"><span
              v-for="(tok, tIdx) in lineTokens"
              :key="tIdx"
              :class="tok.kind ? `tok-${tok.kind}` : undefined"
            >{{ tok.text }}</span></span></span></code></pre>
          </div>

          <div class="term-foot">
            <span>{{ currentTab.summary }}</span>
            <a :href="withBase(currentTab.docHref)" class="term-doc-link">
              {{ currentTab.docLabel }} →
            </a>
          </div>
        </div>
      </div>

      <!-- Part B: Public testnet records -->
      <div class="proof-block">
        <div class="proof-head-row">
          <div>
            <span class="fs-eyebrow">{{ content.proofEyebrow }}</span>
            <h2 class="fs-display-title">{{ content.proofTitle }}</h2>
            <p class="fs-lead">{{ content.proofSubtitle }}</p>
          </div>
          <a
            href="https://fractalmind-labs.github.io/fractalmind-os/explorer/"
            class="fs-pill fs-pill-glass"
            target="_blank"
            rel="noopener"
          >
            <span>{{ content.explorerCta }}</span>
            <svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
              <path d="M5.5 3.5h7v7M12.5 3.5L4 12" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </a>
        </div>

        <div class="testnet-ledger">
          <div v-for="rec in content.records" :key="rec.address" class="ledger-row">
            <strong class="lr-label">{{ rec.label }}</strong>
            <span class="lr-role">{{ rec.role }}</span>
            <code class="lr-addr" :title="rec.address">{{ shortenAddress(rec.address) }}</code>
            <div class="lr-actions">
              <button
                type="button"
                class="lr-btn"
                :class="{ copied: copied === rec.address }"
                aria-live="polite"
                :aria-label="(copied === rec.address ? content.copiedId : content.copyId) + ' ' + rec.label"
                @click="copy(rec.address)"
              >
                {{ copied === rec.address ? content.copiedId : content.copyId }}
              </button>
              <a
                :href="rec.explorerUrl" class="lr-link" target="_blank" rel="noopener"
                :aria-label="content.viewScan + ' · ' + rec.label"
              >
                {{ content.viewScan }} ↗
              </a>
            </div>
            <label v-if="manual === rec.address" class="manual-copy" role="status">
              {{ content.manualLabel }}
              <input readonly :value="manual" @focus="($event.target as HTMLInputElement).select()" />
            </label>
          </div>
        </div>

        <div class="stage-whisper">
          <span class="stage-dot" aria-hidden="true"></span>
          <span>{{ content.stageNote }}</span>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.term-proof-chapter {
  background: var(--fs-void);
  border-bottom: 1px solid var(--fs-hairline);
}

.term-block {
  margin-bottom: clamp(68px, 7.4vw, 100px);
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1.8fr);
  align-items: start;
  gap: 6%;
}

.block-head {
  padding-top: 8px;
  overflow-wrap: anywhere;
}

/* Studio Terminal */
.studio-terminal {
  border-radius: 14px;
  background: var(--fs-void);
  color: var(--fs-ink);
  min-width: 0;
  border: 1px solid var(--fs-hairline-strong);
  overflow: hidden;
}

.manual-copy {
  grid-column: 1 / -1;
  display: grid;
  gap: 8px;
  padding: 16px;
  color: var(--fs-accent);
  font-size: .9rem;
}
.manual-copy :is(input, textarea) {
  background: var(--fs-void);
  border: 1px solid var(--fs-hairline-strong);
  border-radius: 6px;
  padding: 10px;
  font: .85rem/1.5 var(--vp-font-family-mono);
  color: var(--fs-ink);
  width: 100%;
  min-width: 0;
}
.term-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 0 20px;
  border-bottom: 1px solid var(--fs-hairline);
  background: var(--fs-obsidian);
  flex-wrap: wrap;
}

.term-tabs {
  display: flex;
  gap: 24px;
}

.term-tab {
  position: relative;
  border: 0;
  border-bottom: 1.5px solid transparent;
  background: transparent;
  padding: 15px 2px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.78rem;
  color: var(--fs-muted);
  cursor: pointer;
  transition: color 0.16s ease;
}

.term-tab::after {
  content: '';
  position: absolute;
  inset: auto 0 -1.5px;
  height: 1.5px;
  background: var(--fs-orange);
  transform: scaleX(0);
  transition: transform .28s cubic-bezier(.22,.8,.36,1);
}

.term-tab:hover {
  color: var(--fs-silver);
}

.term-tab.active {
  color: var(--fs-ink);
}

.term-tab.active::after { transform: scaleX(1); }

.term-copy {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  flex-shrink: 0;
  border: 1px solid var(--fs-hairline-strong);
  background: var(--fs-elevated);
  color: var(--fs-silver);
  border-radius: 999px;
  padding: 5px 13px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  cursor: pointer;
  transition: color 0.15s ease, border-color 0.15s ease;
}

.term-copy:hover {
  color: var(--fs-ink);
  border-color: var(--fs-specular);
}

.term-copy.copied {
  border-color: var(--fs-ok);
  color: var(--fs-ok);
}

.term-meta {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 10px 22px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  color: var(--fs-muted);
  border-bottom: 1px solid var(--fs-hairline);
}

.term-body {
  padding: 22px 24px;
  overflow: auto;
  max-height: min(54svh, 440px);
}

.term-pre {
  margin: 0;
}

.term-pre code {
  display: block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.84rem;
  line-height: 1.72;
  color: var(--fs-silver);
  background: transparent;
}

.code-line {
  display: flex;
  align-items: baseline;
  min-height: 1.72em;
  animation: fs-appear .28s ease-out backwards;
}

.line-no {
  width: 2.2ch;
  margin-right: 20px;
  text-align: right;
  font-size: 0.74rem;
  color: #929e95;
  user-select: none;
  flex-shrink: 0;
}

.line-body {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  min-width: 0;
}

.tok-comment { color: var(--fs-muted); font-style: italic; }
.tok-string { color: var(--fs-ok); }
.tok-keyword, .tok-type { color: var(--fs-ink); font-weight: 500; }
.tok-cmd, .tok-key { color: var(--fs-accent); }
.tok-flag, .tok-num { color: #ebc180; }

.term-foot {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  flex-wrap: wrap;
  padding: 14px 22px;
  border-top: 1px solid var(--fs-hairline);
  background: var(--fs-obsidian);
  font-size: 0.84rem;
  color: var(--fs-silver);
}

.term-doc-link {
  font-family: var(--vp-font-family-mono);
  font-size: 0.78rem;
  color: var(--fs-accent);
}

.term-doc-link:hover {
  text-decoration: underline;
}

/* Proof Ledger */
.proof-head-row {
  display: flex;
  justify-content: space-between;
  align-items: flex-end;
  gap: 24px;
  flex-wrap: wrap;
  margin-bottom: 44px;
}

.testnet-ledger {
  border-top: 1px solid var(--fs-hairline);
  margin-bottom: 24px;
}

.ledger-row {
  display: grid;
  grid-template-columns: 220px minmax(0, 1fr) 210px auto;
  align-items: center;
  gap: 18px;
  padding: 18px 4px;
  border-bottom: 1px solid var(--fs-hairline);
}

.lr-label {
  font-size: 0.94rem;
  font-weight: 500;
  color: var(--fs-ink);
}

.lr-role {
  font-size: 0.84rem;
  color: var(--fs-silver);
}

.lr-addr {
  font-family: var(--vp-font-family-mono);
  font-size: 0.78rem;
  color: var(--fs-accent);
  background: transparent;
}

.lr-actions {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.lr-btn,
.lr-link {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  padding: 5px 11px;
  border-radius: 999px;
  border: 1px solid var(--fs-hairline);
  color: var(--fs-silver);
  background: transparent;
  cursor: pointer;
  transition: border-color 0.15s ease, color 0.15s ease;
}

.lr-btn:hover,
.lr-link:hover {
  border-color: var(--fs-hairline-strong);
  color: var(--fs-ink);
}

.lr-btn.copied {
  border-color: var(--fs-ok);
  color: var(--fs-ok);
}

.stage-whisper {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  color: var(--fs-muted);
}

.stage-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--fs-ok);
}

@media (max-width: 960px) {
  .term-block {
    grid-template-columns: minmax(0, 1fr);
    gap: 28px;
  }
  .ledger-row {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 8px 16px;
    padding: 18px 0;
  }
}

@media (max-width: 640px) {
  .ledger-row { grid-template-columns: minmax(0, 1fr); }
  .term-foot { padding-inline: 14px; }
  .term-bar { padding: 0 12px; gap: 8px; }
  .term-tabs { gap: 4px; width: 100%; justify-content: space-between; }
  .term-tab { font-size: .72rem; padding-block: 10px; }
  .term-copy, .lr-btn, .lr-link { min-height: 40px; padding: 8px 14px; }
  .term-meta { gap: 10px; overflow-wrap: anywhere; padding: 6px 12px; }
  .term-body {
    padding: 16px 14px;
  }
  .line-body { white-space: pre-wrap; overflow-wrap: anywhere; }
  .term-pre code {
    font-size: 0.8rem;
  }
  .line-no {
    margin-right: 12px;
  }
}
</style>
