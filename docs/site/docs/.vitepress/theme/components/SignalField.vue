<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useSiteMotion } from '../composables/useSiteMotion'
import { randomSource } from '../scene/geometry'

const { paused } = useSiteMotion()
const field = ref<HTMLCanvasElement>()
let dispose: (() => void) | undefined

// Counter-propagating waves fold the surface. The moving points sample the
// same surface as the contour lines, keeping them attached through a fold.
function surface(u: number, depth: number, t: number) {
  const angle = u * 6 - 1.2
  const phase = depth * 2.45
  return .48 + (.19 + .045 * depth) * Math.sin(angle + phase - t * .32)
    + .135 * Math.sin(angle * 1.64 - phase + t * .19)
    + .17 * (depth - .5) * Math.cos(u * 15 - t * .41)
}

const random = randomSource()
const points = Array.from({ length: 260 }, (_, i) => ({
  start: random(),
  depth: random(),
  lift: i % 8 ? (random() - .5) * 86 : 0,
}))

function draw(ctx: CanvasRenderingContext2D, w: number, h: number, t: number) {
  ctx.clearRect(0, 0, w, h)
  const samples = Math.min(180, Math.ceil(w / 7))
  const rows = w < 640 ? 24 : 42
  for (let j = 0; j <= rows; j++) {
    const depth = j / rows
    ctx.beginPath()
    for (let i = 0; i <= samples; i++) {
      const u = i / samples
      ctx.lineTo(u * w, surface(u, depth, t) * h)
    }
    ctx.strokeStyle = j % 6 === 0 ? '#bc331692' : '#f347245e'
    ctx.lineWidth = j % 6 === 0 ? 1 : .45 + depth * .38
    ctx.stroke()
  }
  const count = Math.min(points.length, Math.ceil(w / 5))
  for (let i = 0; i < count; i++) {
    const point = points[i]
    const depth = Math.round(point.depth * rows) / rows
    const u = (point.start + t * (.028 + depth * .038)) % 1
    const y = surface(u, depth, t) * h + point.lift
    const size = point.lift ? 1 + depth : 2 + depth * 1.5
    ctx.fillStyle = point.lift ? '#f3472478' : '#bc3316'
    ctx.fillRect(u * w - size / 2, y - size / 2, size, size)
  }
}

onMounted(() => {
  const canvas = field.value
  const ctx = canvas?.getContext('2d')
  if (!canvas || !ctx) return
  let visible = false
  let frame = 0, seconds = 0, last = 0
  let w = 0, h = 0

  const tick = (now: number) => {
    // Limit work to about 30 fps, even on high-refresh displays.
    if (now - last >= 32) {
      seconds += Math.min(64, now - last) / 1000
      last = now
      draw(ctx, w, h, seconds)
    }
    frame = requestAnimationFrame(tick)
  }
  const sync = () => {
    cancelAnimationFrame(frame)
    if (!visible || document.hidden) return
    w = canvas.clientWidth
    h = canvas.clientHeight
    if (!w || !h) return
    const scale = Math.min(1.5, devicePixelRatio, Math.sqrt(1100000 / (w * h)))
    canvas.width = Math.round(w * scale)
    canvas.height = Math.round(h * scale)
    ctx.setTransform(canvas.width / w, 0, 0, canvas.height / h, 0, 0)
    draw(ctx, w, h, seconds)
    if (!paused.value) {
      last = performance.now()
      frame = requestAnimationFrame(tick)
    }
  }
  const resize = new ResizeObserver(sync)
  const viewport = new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting
    sync()
  })
  resize.observe(canvas)
  viewport.observe(canvas)
  document.addEventListener('visibilitychange', sync)
  watch(paused, sync)
  dispose = () => {
    cancelAnimationFrame(frame)
    resize.disconnect()
    viewport.disconnect()
    document.removeEventListener('visibilitychange', sync)
  }
})
onUnmounted(() => dispose?.())
</script>

<template>
  <canvas
    ref="field" class="signal-field" aria-hidden="true"
    :style="{ animationPlayState: paused ? 'paused' : undefined }"
  />
</template>

<style scoped>
.signal-field {
  position: absolute;
  left: 0;
  width: 100%;
  pointer-events: none;
  mask-image: linear-gradient(transparent, #000 18% 82%, transparent);
}
@supports (animation-timeline: view()) {
  @media (prefers-reduced-motion: no-preference) {
    .signal-field {
      animation: drift linear both;
      animation-timeline: view();
    }
  }
}
@keyframes drift {
  from { transform: translateY(7%) scaleX(1.03); }
  to { transform: translateY(-9%) scaleX(1.14); }
}
</style>
