<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { withBase } from 'vitepress'
import { useSiteMotion } from '../composables/useSiteMotion'
import { artWidth, artHeight, createFlow } from '../scene/canopy'

const { paused } = useSiteMotion()
const poster = ref<HTMLImageElement>()
const canvas = ref<HTMLCanvasElement>()
const running = ref(false)
let dispose: (() => void) | undefined

onMounted(() => {
  const layer = canvas.value
  const image = poster.value
  const ctx = layer?.getContext('2d')
  const base = document.createElement('canvas')
  const stamp = base.getContext('2d')
  if (!layer || !image || !ctx || !stamp || !window.Path2D) return

  const draw = createFlow()
  let visible = false
  let frame = 0, last = 0, time = 0
  let x = 0, y = 0, targetX = 0, targetY = 0, focus = 0, over = false
  const aim = (event: PointerEvent) => {
    if (paused.value) return
    targetX = event.offsetX / layer.clientWidth * artWidth
    targetY = event.offsetY / layer.clientHeight * artHeight
    if (!over) { x = targetX; y = targetY }
    over = true
  }
  function leave() { over = false }

  const tick = (now: number) => {
    frame = requestAnimationFrame(tick)
    if (now - last < (over ? 15 : 31)) return
    const dt = Math.min(64, now - last) / 1000
    last = now
    time += dt
    const ease = 1 - Math.exp(-dt * 8)
    x += (targetX - x) * ease
    y += (targetY - y) * ease
    focus += (Number(over) - focus) * ease
    ctx.clearRect(0, 0, artWidth, artHeight)
    ctx.drawImage(base, 0, 0, artWidth, artHeight)
    draw(ctx, time, x, y, focus)
    running.value = true
  }
  const sync = () => {
    cancelAnimationFrame(frame)
    if (paused.value || !visible || document.hidden || !image.naturalWidth) {
      if (paused.value) { running.value = over = false; focus = 0 }
      return
    }
    const w = layer.clientWidth, h = layer.clientHeight
    if (!w || !h) return
    // Rasterize the detailed outline once per size, not on every animation frame.
    const scale = Math.min(Math.max(1.3, devicePixelRatio), 2, Math.sqrt(1500000 / (w * h)))
    const width = Math.round(w * scale), height = Math.round(h * scale)
    if (width !== base.width || height !== base.height) {
      base.width = layer.width = width
      base.height = layer.height = height
      stamp.drawImage(image, 0, 0, width, height)
      ctx.setTransform(width / artWidth, 0, 0, height / artHeight, 0, 0)
    }
    last = performance.now() - 34
    tick(performance.now())
  }

  const viewport = new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting
    sync()
  })
  const resize = new ResizeObserver(sync)
  viewport.observe(layer)
  resize.observe(layer)
  image.addEventListener('load', sync)
  document.addEventListener('visibilitychange', sync)
  layer.addEventListener('pointermove', aim)
  layer.addEventListener('pointerdown', aim)
  layer.addEventListener('pointerleave', leave)
  layer.addEventListener('pointercancel', leave)
  watch(paused, sync)
  dispose = () => {
    cancelAnimationFrame(frame)
    viewport.disconnect()
    resize.disconnect()
    image.removeEventListener('load', sync)
    document.removeEventListener('visibilitychange', sync)
    layer.removeEventListener('pointermove', aim)
    layer.removeEventListener('pointerdown', aim)
    layer.removeEventListener('pointerleave', leave)
    layer.removeEventListener('pointercancel', leave)
  }
})
onUnmounted(() => dispose?.())
</script>

<template>
  <div class="grove" aria-hidden="true">
    <div class="canopy" :class="{ running }">
      <img ref="poster" :src="withBase('/canopy.svg')" alt="" fetchpriority="high" draggable="false" />
      <canvas ref="canvas" />
    </div>
  </div>
</template>

<style scoped>
.grove {
  position: absolute;
  inset: 0;
  container-type: size;
  overflow: clip;
}
.canopy {
  position: absolute;
  width: max(100cqw, 111.328125cqh);
  aspect-ratio: 1140 / 1024;
  top: 50%;
  translate: 0 -50%;
  transform-origin: 64% 86%;
}
img, canvas { display: block; width: 100%; height: 100%; }
canvas { position: absolute; inset: 0; opacity: 0; }
.running canvas { opacity: 1; }
.running img { opacity: 0; }
@media (prefers-reduced-motion: no-preference) {
  .grove { animation: branch-out 1.35s cubic-bezier(.24,.68,.16,1) backwards; }
  @supports (animation-timeline: view()) {
    .canopy {
      animation: travel linear both;
      animation-timeline: view();
      animation-range: exit 0% exit 100%;
    }
  }
}
@keyframes branch-out {
  0%, 99% {
    mask-image: radial-gradient(ellipse at 64% 82%, #000 42%, transparent 68%);
    mask-position: 64% 82%;
    mask-repeat: no-repeat;
  }
  0% { mask-size: 58% 58%; opacity: .62; }
  99% { mask-size: 280% 280%; opacity: 1; }
}
@keyframes travel { from { scale: 1; } to { scale: 1.15; } }
@media (max-width: 860px) {
  .canopy {
    top: 0;
    right: 0;
    width: 130.254cqh;
    translate: 61% -20%;
    transform-origin: top left;
    transform: rotate(28deg);
    animation: none;
  }
}
</style>
