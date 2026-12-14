<script setup lang="ts">
import { computed } from 'vue'
import { withBase } from 'vitepress'
import { ArrowUpRight } from '@lucide/vue'
import { useSiteLang } from '../composables/useSiteLang'
import { SITE_CONTENT } from '../data/siteContent'

const { lang } = useSiteLang()
const metrics = computed(() => SITE_CONTENT[lang.value].manifesto.metrics)
</script>

<template>
  <nav data-reveal class="metrics-ledger fs-container" :aria-label="lang === 'zh' ? '系统能力' : 'System capabilities'">
    <a v-for="m in metrics" :key="m.href" :href="withBase(m.href)" class="metric-cell">
      <span class="metric-val">{{ m.value }} <ArrowUpRight :size="17" /></span>
      <span>{{ m.label }}</span>
    </a>
  </nav>
</template>

<style scoped>
.metrics-ledger {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  padding-block: clamp(30px, 4vw, 58px);
  gap: 24px 0;
}
.metric-cell {
  display: flex;
  flex-direction: column;
  align-items: start;
  gap: 8px;
  color: var(--fs-muted);
  font-size: .85rem;
  line-height: 1.5;
  padding-inline: clamp(16px, 2.4vw, 38px) 12px;
  border-left: 1px solid var(--fs-hairline-strong);
}
.metric-cell:first-child { padding-left: 0; border-left: 0; }
.metric-val {
  display: flex;
  align-items: center;
  gap: 12px;
  font-family: var(--fs-display);
  font-size: clamp(1.35rem, 2.5vw, 2.2rem);
  font-weight: 480;
  line-height: 1.24;
  letter-spacing: -.035em;
  color: var(--fs-ink);
}
.metric-cell svg { color: var(--fs-orange); transition: transform .22s; }
.metric-cell:hover .metric-val, .metric-cell:hover svg { color: var(--fs-accent); }
.metric-cell:hover svg { transform: translate(2px, -2px); }
@media (max-width: 860px) {
  .metrics-ledger { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .metric-cell:nth-child(odd) { padding-left: 0; border-left: 0; }
  .metric-cell { font-size: .78rem; padding-right: 0; }
  .metric-val { gap: 6px; font-size: clamp(1.14rem, 4.6vw, 1.52rem); }
  .metric-val svg { width: 14px; }
}
</style>
