<script setup lang="ts">
import { computed } from 'vue'
import { withBase } from 'vitepress'
import { useSiteLang } from '../composables/useSiteLang'
import { SITE_CONTENT } from '../data/siteContent'

const { lang } = useSiteLang()
const content = computed(() => SITE_CONTENT[lang.value].value)
const to = (href: string) => (href.startsWith('/') ? withBase(href) : href)
</script>

<template>
  <section id="value" class="value-chapter" aria-labelledby="value-title">
    <div class="fs-container">
      <div class="sec-head">
        <span class="fs-eyebrow">{{ content.eyebrow }}</span>
        <h2 id="value-title" class="fs-display-title">{{ content.title }}</h2>
        <p class="fs-lead">{{ content.subtitle }}</p>
      </div>

      <div class="value-grid">
        <article v-for="item in content.items" :key="item.name" class="value-item">
          <h3>{{ item.name }}</h3>
          <p>{{ item.promise }}</p>
          <ul :aria-label="item.name + ' · ' + content.checkLabel">
            <li v-for="fact in item.facts" :key="fact.text">
              <span class="state" :data-state="fact.state">{{ content.stateLabels[fact.state] }}</span>
              {{ fact.text }}
              <a :href="to(fact.href)">{{ fact.source }}</a>
            </li>
          </ul>
        </article>
      </div>

      <h3 class="paths-title">{{ content.pathsTitle }}</h3>
      <div class="paths">
        <a v-for="path in content.paths" :key="path.href" :href="to(path.href)" class="path">
          <strong>{{ path.title }}</strong>
          <span>{{ path.get }}</span>
          <span class="needs">{{ path.needs }}</span>
          <span class="go">{{ path.cta }} <span class="vpi-arrow-right" aria-hidden="true" /></span>
        </a>
      </div>
      <p class="paths-note">{{ content.pathsNote }}</p>
    </div>
  </section>
</template>

<style scoped>
.value-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: clamp(24px, 3.4vw, 52px);
  margin-top: clamp(30px, 4vw, 54px);
}
.value-item { border-top: 1px solid var(--fs-hairline-strong); padding-top: 20px; }
.value-item h3 { font: 550 1.5rem/1.25 var(--fs-display); color: var(--fs-ink); }
.value-item > p { margin: 8px 0 18px; color: var(--fs-silver); line-height: 1.55; }
.value-item ul { list-style: none; margin: 0; padding: 0; }
.value-item li {
  border-top: 1px solid var(--fs-hairline);
  padding: 13px 0;
  color: var(--fs-ink);
  font-size: .93rem;
  line-height: 1.55;
}
.value-item li a, .go { color: var(--fs-accent); font-weight: 500; }
.value-item li a { white-space: nowrap; text-decoration: underline; text-underline-offset: 3px; }
.state {
  display: block;
  width: fit-content;
  margin-bottom: 5px;
  color: var(--fs-muted);
  font-size: .78rem;
  font-weight: 550;
}
.state[data-state='released'], .state[data-state='main'] { color: var(--fs-ok); }
.paths-title { margin-top: clamp(34px, 4.6vw, 62px) !important; font: 550 1.3rem/1.3 var(--fs-display); color: var(--fs-ink); }
.paths { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 18px; margin-top: 18px; }
.path {
  display: flex;
  flex-direction: column;
  gap: 9px;
  padding: clamp(18px, 2.4vw, 28px);
  border: 1px solid var(--fs-hairline-strong);
  border-radius: 8px;
  color: var(--fs-silver);
  line-height: 1.55;
  transition: border-color .2s;
}
.path:hover { border-color: var(--fs-accent); }
.path strong { color: var(--fs-ink); font-size: 1.1rem; font-weight: 600; }
.needs { color: var(--fs-muted); font-size: .88rem; }
.go { display: inline-flex; align-items: center; gap: 8px; margin-top: auto; padding-top: 6px; }
.paths-note { margin: 16px 0 0; color: var(--fs-muted); font-size: .86rem; }
@media (max-width: 860px) {
  .value-grid, .paths { grid-template-columns: minmax(0, 1fr); }
}
</style>
