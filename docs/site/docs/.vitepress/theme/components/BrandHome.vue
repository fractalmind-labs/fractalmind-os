<script setup lang="ts">
import { provideSiteMotion } from '../composables/useSiteMotion'
import { useSiteLang } from '../composables/useSiteLang'
import FlagshipNav from './FlagshipNav.vue'
import SpatialHero from './SpatialHero.vue'
import ValueChapter from './ValueChapter.vue'
import ManifestoChapter from './ManifestoChapter.vue'
import AppShowcaseChapter from './AppShowcaseChapter.vue'
import SpatialPlanesChapter from './SpatialPlanesChapter.vue'
import LoopAndStackChapter from './LoopAndStackChapter.vue'
import TerminalAndProofChapter from './TerminalAndProofChapter.vue'
import FlagshipFooter from './FlagshipFooter.vue'

const { page, paused } = provideSiteMotion()
const { lang } = useSiteLang()
</script>

<template>
  <div ref="page" class="fs-page" :class="{ 'is-still': paused }" :lang="lang === 'zh' ? 'zh-CN' : 'en'">
    <FlagshipNav />
    <main id="main" tabindex="-1">
      <SpatialHero />
      <ValueChapter />
      <AppShowcaseChapter />
      <ManifestoChapter />
      <SpatialPlanesChapter />
      <LoopAndStackChapter />
      <TerminalAndProofChapter />
    </main>
    <FlagshipFooter />
  </div>
</template>
