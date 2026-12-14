<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { CirclePause, CirclePlay } from '@lucide/vue'
import { VPSocialLink } from 'vitepress/theme'
import { useRoute, withBase } from 'vitepress'
import { useSiteLang } from '../composables/useSiteLang'
import { useSiteMotion } from '../composables/useSiteMotion'
import { SITE_CONTENT } from '../data/siteContent'

const route = useRoute()
const { lang, initSiteLang, setLang } = useSiteLang()
const content = computed(() => SITE_CONTENT[lang.value].nav)
const { paused, reduced, toggle } = useSiteMotion()
const motionLabel = computed(() => lang.value === 'zh'
  ? (paused.value ? '播放页面动效' : '暂停页面动效')
  : (paused.value ? 'Play page motion' : 'Pause page motion'))

const menuButton = ref<HTMLButtonElement>()
const header = ref<HTMLElement>()
const mobileOpen = ref(false)

function isActive(href: string) {
  const target = withBase(href)
  return route.path === target || route.path === `${target}.html`
}

function closeMenu() {
  if (mobileOpen.value) {
    mobileOpen.value = false
    menuButton.value?.focus()
  }
}

function onFocusOut(event: FocusEvent) {
  if (event.relatedTarget && !header.value?.contains(event.relatedTarget as Node)) {
    mobileOpen.value = false
  }
}

function resetMenu() {
  mobileOpen.value = false
}
let desktop: MediaQueryList
onMounted(() => {
  initSiteLang()
  desktop = window.matchMedia('(min-width: 861px)')
  desktop.addEventListener('change', resetMenu)
})
watch(() => route.path, resetMenu)
onUnmounted(() => desktop.removeEventListener('change', resetMenu))
</script>

<template>
  <header ref="header" class="fs-nav" :class="{ open: mobileOpen }" @keydown.esc="closeMenu" @focusout="onFocusOut">
    <a class="skip" href="#main" @click="resetMenu">{{ lang === 'zh' ? '跳到主要内容' : 'Skip to content' }}</a>
    <div class="fs-nav-inner fs-container">
      <!-- Brand Mark -->
      <a :href="withBase('/')" class="fs-brand" @click="mobileOpen = false">
        <img :src="withBase('/lockup.svg')" width="162" height="25" alt="FractalMind" />
      </a>

      <nav class="fs-nav-links" aria-label="Primary">
        <a
          v-for="item in content.links"
          :key="item.href"
          :href="item.external ? item.href : withBase(item.href)"
          :target="item.external ? '_blank' : undefined"
          :rel="item.external ? 'noopener' : undefined"
          class="fs-nav-link"
          :aria-current="!item.external && isActive(item.href) ? 'page' : undefined"
          :class="{ active: !item.external && isActive(item.href) }"
        >
          <span>{{ item.label }}</span>
          <svg
            v-if="item.external"
            width="11"
            height="11"
            viewBox="0 0 12 12"
            fill="none"
            stroke="currentColor"
            stroke-width="1.3"
            aria-hidden="true"
          >
            <path d="M4 2.5h5.5V8M9.5 2.5L3 9" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
        </a>
      </nav>

      <!-- Right Controls -->
      <div class="fs-nav-actions">
        <button
          v-if="!reduced" class="motion-switch" type="button"
          :aria-label="motionLabel" :title="motionLabel" @click="toggle"
        >
          <component :is="paused ? CirclePlay : CirclePause" :size="19" :stroke-width="1.6" aria-hidden="true" />
        </button>
        <VPSocialLink class="repo-link" icon="github" link="https://github.com/fractalmind-labs/fractalmind-os" aria-label="GitHub" />
        <div class="fs-lang-switch" role="group" aria-label="Language">
          <button
            type="button"
            class="fs-lang-opt"
            :class="{ active: lang === 'en' }"
            :aria-pressed="lang === 'en'"
            @click="setLang('en')"
          >
            EN
          </button>
          <span class="fs-lang-sep" aria-hidden="true">/</span>
          <button
            type="button"
            class="fs-lang-opt"
            :class="{ active: lang === 'zh' }"
            :aria-pressed="lang === 'zh'"
            @click="setLang('zh')"
          >
            中文
          </button>
        </div>

        <a :href="withBase('/guide/quick-start')" class="fs-nav-cta">
          {{ content.cta }}
        </a>

        <button
          type="button"
          class="fs-menu-btn"
          :aria-expanded="mobileOpen"
          ref="menuButton"
          aria-controls="mobile-navigation"
          :aria-label="lang === 'zh' ? '菜单' : 'Menu'"
          @click="mobileOpen = !mobileOpen"
        >
          <span class="menu-line" :class="{ open: mobileOpen }"></span>
          <span class="menu-line" :class="{ open: mobileOpen }"></span>
        </button>
      </div>
    </div>

    <div v-show="mobileOpen" id="mobile-navigation" class="fs-mobile-drawer">
      <nav class="fs-mobile-links" aria-label="Mobile navigation">
        <a
          v-for="item in content.links"
          :key="item.href"
          :href="item.external ? item.href : withBase(item.href)"
          :target="item.external ? '_blank' : undefined"
          :rel="item.external ? 'noopener' : undefined"
          class="fs-mobile-link"
          @click="mobileOpen = false"
        >
          <span>{{ item.label }}</span>
          <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true">
            <path d="M4 8h8M8.5 4.5L12 8l-3.5 3.5" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
        </a>
        <a href="https://github.com/fractalmind-labs/fractalmind-os" class="fs-mobile-link" target="_blank" rel="noopener" @click="resetMenu">GitHub ↗</a>
        <a :href="withBase('/guide/quick-start')" class="fs-pill fs-pill-white fs-mobile-cta" @click="mobileOpen = false">
          {{ content.cta }}
        </a>
      </nav>
    </div>
  </header>
</template>

<style scoped>
.fs-nav {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  z-index: 60;
  background: var(--fs-paper);
  border-bottom: 1px solid var(--fs-hairline);
}
@supports (animation-timeline: scroll()) {
  @media (prefers-reduced-motion: no-preference) {
    .fs-nav::after {
      content: '';
      position: absolute;
      inset: auto 0 -1px;
      height: 1px;
      transform-origin: left;
      background: var(--fs-orange);
      animation: reading linear both;
      animation-timeline: scroll(root);
    }
  }
}
@keyframes reading {
  from { transform: scaleX(0); }
  to { transform: scaleX(1); }
}
.skip {
  position: absolute;
  top: -100px;
  padding: 12px;
  background: var(--fs-obsidian);
}
.skip:focus { top: 10px; }
.fs-nav .repo-link { color: var(--fs-ink); display: grid; place-items: center; width: 32px; height: 40px; font-size: 19px; }
.motion-switch {
  display: grid;
  place-items: center;
  width: 32px;
  height: 40px;
  color: var(--fs-silver);
  transition: color .2s, scale .3s;
}
.motion-switch:hover, .motion-switch:focus-visible { color: var(--fs-accent); scale: 1.08; }
.fs-nav-inner {
  height: 72px;
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  gap: 16px;
}

.fs-brand {
  display: inline-flex;
  align-items: center;
  justify-self: start;
  min-height: 44px;
}

.fs-nav-links {
  display: inline-flex;
  align-items: center;
  gap: 28px;
}

.fs-nav-link {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 0.9rem;
  font-weight: 400;
  color: var(--fs-silver);
  transition: color 0.18s ease;
}

.fs-nav-link:hover,
.fs-nav-link.active {
  color: var(--fs-accent);
}
.fs-nav-link::after {
  content: '';
  position: absolute;
  inset: auto 0 -5px;
  height: 1px;
  background: currentColor;
  scale: 0 1;
  transform-origin: right;
  transition: scale .38s cubic-bezier(.2,.78,.22,1);
}
.fs-nav-link:is(:hover, :focus-visible, .active)::after {
  scale: 1 1;
  transform-origin: left;
}

.fs-nav-actions {
  white-space: nowrap;
  display: inline-flex;
  align-items: center;
  gap: 16px;
  justify-self: end;
}

.fs-lang-switch {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
}

.fs-lang-opt {
  border: 0;
  background: transparent;
  padding: 10px 5px;
  color: var(--fs-muted);
  cursor: pointer;
  transition: color 0.16s ease;
}

.fs-lang-opt:hover {
  color: var(--fs-silver);
}

.fs-lang-opt.active {
  color: var(--fs-ink);
  font-weight: 500;
}

.fs-lang-sep {
  color: var(--fs-hairline-strong);
  user-select: none;
}

.fs-nav-cta {
  display: inline-flex;
  align-items: center;
  height: 36px;
  padding: 0 15px;
  border-radius: 7px;
  background: var(--fs-ink);
  color: var(--fs-void);
  font-size: 0.8rem;
  font-weight: 500;
  letter-spacing: -0.01em;
  transition: transform 0.18s ease, background-color 0.18s ease;
}

.fs-nav-cta:hover {
  background: var(--fs-accent);
  transform: translateY(-1px);
}

.fs-menu-btn {
  display: none;
  flex-direction: column;
  justify-content: center;
  align-items: center;
  gap: 5px;
  width: 40px;
  height: 40px;
  border: 1px solid var(--fs-hairline-strong);
  border-radius: 7px;
  background: transparent;
  cursor: pointer;
}

.menu-line {
  width: 14px;
  height: 1.3px;
  background: var(--fs-ink);
  transition: transform 0.2s ease;
}

.menu-line.open:first-child {
  transform: translateY(3px) rotate(45deg);
}

.menu-line.open:last-child {
  transform: translateY(-3px) rotate(-45deg);
}

.fs-mobile-drawer {
  border-top: 1px solid var(--fs-hairline);
  background: var(--fs-paper);
  max-height: calc(100dvh - 64px);
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 24px 20px 40px;
}

.fs-mobile-links {
  display: grid;
  gap: 4px;
}

.fs-mobile-link {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 13px 4px;
  font-size: 1rem;
  color: var(--fs-silver);
  border-bottom: 1px solid var(--fs-hairline);
}

.fs-mobile-link:hover {
  color: var(--fs-ink);
}

.fs-mobile-cta {
  margin-top: 18px;
  width: 100%;
}

@media (min-width: 861px) and (max-width: 1080px) {
  .fs-nav-inner { grid-template-columns: auto 1fr auto; }
  .fs-nav-links { gap: 18px; justify-self: center; }
  .fs-nav-actions { gap: 10px; }
}
@media (max-width: 860px) {
  .fs-nav-inner {
    grid-template-columns: auto 1fr;
    padding: 0 20px;
    height: 64px;
  }
  .fs-nav-links,
  .fs-nav-cta {
    display: none;
  }
  .fs-menu-btn {
    display: inline-flex;
  }
}
@media (max-width: 540px) {
  .fs-nav .repo-link { display: none; }
  .fs-nav-actions { gap: 8px; }
  .fs-nav-inner { gap: 4px; padding-inline: 16px; }
  .fs-brand img { width: 137px; height: auto; }
}
@media (max-width: 350px) {
  .fs-nav-inner { padding-inline: 10px; }
  .fs-lang-switch, .fs-nav-actions { gap: 0; }
  .fs-brand img { width: 128px; }
}
</style>
