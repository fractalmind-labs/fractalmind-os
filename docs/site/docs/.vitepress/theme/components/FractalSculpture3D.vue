<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { withBase } from 'vitepress'
import { Expand, Orbit, Pause, Play, RotateCcw, Shrink } from '@lucide/vue'
import { useSiteLang } from '../composables/useSiteLang'
import { useSiteMotion } from '../composables/useSiteMotion'
import type { mountScene } from '../scene/controller'

const props = defineProps<{ activeDepth: number; ambient?: boolean }>()
const { lang } = useSiteLang()
const zh = computed(() => lang.value === 'zh')
const canvas = ref<HTMLCanvasElement>()
const backup = ref<HTMLCanvasElement>()
const { paused: pagePaused } = useSiteMotion()
const modelPaused = ref(false)
const paused = computed(() => pagePaused.value || modelPaused.value)
const expanded = ref(false)
const settings = computed(() => ({ level: props.activeDepth, expanded: expanded.value, paused: paused.value }))
const motionLabel = computed(() => paused.value
  ? (zh.value ? '播放动画' : 'Play animation') : (zh.value ? '暂停动画' : 'Pause animation'))
const splitLabel = computed(() => expanded.value
  ? (zh.value ? '组合' : 'Assemble') : (zh.value ? '拆解' : 'Explode'))
const resetLabel = computed(() => zh.value ? '重置视角' : 'Reset view')
let scene: ReturnType<typeof mountScene> | undefined

function reset() {
  expanded.value = false
  scene?.reset()
}

watch(() => props.activeDepth, () => { expanded.value = false })
watch(settings, next => scene?.update(next))
onMounted(async () => {
  const { mountScene } = await import('../scene/controller')
  if (canvas.value && backup.value) {
    scene = mountScene(canvas.value, backup.value, settings.value, Boolean(props.ambient), withBase('/logo.svg'))
  }
})
onUnmounted(() => {
  scene?.destroy()
})
</script>

<template>
  <div class="sculpture" :class="{ ambient }" :aria-hidden="ambient || undefined">
    <div class="volume">
      <canvas ref="backup" aria-hidden="true" hidden />
      <canvas
        ref="canvas"
        :tabindex="ambient ? undefined : 0"
        role="group"
        :aria-label="zh ? '三维分形模型，拖动或按方向键旋转，Home 键重置' : '3D fractal. Drag or use arrow keys to rotate. Home resets the view.'"
        @keydown.left.prevent="scene?.rotate(.23, 0)"
        @keydown.right.prevent="scene?.rotate(-.23, 0)"
        @keydown.up.prevent="scene?.rotate(0, -.18)"
        @keydown.down.prevent="scene?.rotate(0, .18)"
        @keydown.home.prevent="reset"
      />
    </div>
    <div v-if="!ambient" class="model-tools" role="group" :aria-label="zh ? '分形视图' : 'Fractal view'">
      <span class="drag-hint"><Orbit :size="15" />{{ zh ? '拖动旋转' : 'Drag to rotate' }}</span>
      <button
        v-if="activeDepth > 0" type="button" :class="{ engaged: expanded }"
        @click="expanded = !expanded"
      >
        <Shrink v-if="expanded" :size="15" /><Expand v-else :size="15" />{{ splitLabel }}
      </button>
      <button type="button" :aria-label="resetLabel" :title="resetLabel" @click="reset">
        <RotateCcw :size="15" />
      </button>
      <button v-if="!pagePaused" type="button" :aria-label="motionLabel" :title="motionLabel" @click="modelPaused = !modelPaused">
        <Play v-if="paused" :size="15" /><Pause v-else :size="15" />
      </button>
    </div>
  </div>
</template>

<style scoped>
.sculpture, .volume, canvas { position: absolute; inset: 0; width: 100%; height: 100%; }
.volume {
  height: calc(100% - 32px);
  background: radial-gradient(ellipse 38% 5% at 50% 89%, rgb(28 33 31 / 12%), transparent);
  mask-image: linear-gradient(to right, transparent, black 12% 88%, transparent),
              linear-gradient(transparent, black 9% 91%, transparent);
  mask-composite: intersect;
}
canvas[hidden] { display: none; }
canvas { touch-action: pan-y pinch-zoom; cursor: grab; }
canvas:active { cursor: grabbing; }
@supports not (mask-composite: intersect) {
  .volume { mask-image: radial-gradient(ellipse 50% 53%, black 78%, transparent); }
}
.volume:has(canvas:focus-visible)::after {
  content: '';
  position: absolute;
  inset: 9% 15%;
  outline: 2px solid var(--fs-accent);
  border-radius: 14px;
  pointer-events: none;
}
.ambient { pointer-events: none; opacity: .76; }
.ambient .volume { height: 100%; }
.model-tools {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 2px;
  position: absolute;
  bottom: 18px;
  left: 50%;
  transform: translateX(-50%);
  font-size: .77rem;
  font-weight: 450;
  letter-spacing: .005em;
  white-space: nowrap;
  color: var(--fs-muted);
}
.model-tools :deep(svg) { stroke-width: 1.65; }
.model-tools button, .drag-hint {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
}
.drag-hint::after {
  content: '';
  height: 12px;
  width: 1px;
  margin: 0 4px 0 8px;
  background: var(--fs-hairline-strong);
}
.model-tools button {
  min-width: 36px;
  min-height: 36px;
  padding-inline: 7px;
  color: var(--fs-silver);
  border-radius: 9px;
  transition: color .2s, background-color .2s;
}
.model-tools button:is(:hover, :focus-visible), .model-tools button.engaged {
  background: color-mix(in srgb, var(--fs-orange) 9%, var(--fs-void));
  color: var(--fs-accent);
}
.model-tools button:focus-visible { outline: 2px solid var(--fs-accent); outline-offset: 2px; }
@media (max-width: 860px) {
  .model-tools { bottom: 10px; }
  .model-tools button { min-width: 42px; min-height: 42px; }
}
</style>
