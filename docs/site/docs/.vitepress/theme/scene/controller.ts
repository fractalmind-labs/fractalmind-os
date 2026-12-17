import { createRenderer, type SceneFrame } from './renderer'
import { drawStructure } from '../fractal'

interface Settings {
  level: number
  paused: boolean
  expanded: boolean
}

const ease = (x: number) => x * x * (3 - 2 * x)
const clamp = (x: number, min = 0, max = 1) => Math.min(max, Math.max(min, x))

export function mountScene(canvas: HTMLCanvasElement, backup: HTMLCanvasElement, settings: Settings, ambient: boolean, logoUrl: string) {
  let gpu: ReturnType<typeof createRenderer> | undefined
  let software: CanvasRenderingContext2D | null = null
  let width = 0, height = 0, ratio = 1
  let visible = false, frame = 0, last = 0
  let time = 0, progress = 0, scroll = 0
  let yaw = 0, pitch = 0, aimX = 0, aimY = 0
  let spread = Number(settings.expanded), level = settings.level
  let entrance = settings.paused ? 1 : 0, transition = 1
  let velocity = 0
  let drag: { id: number; x: number; y: number; at: number } | null = null
  let logo: HTMLImageElement | undefined
  let imprint: HTMLCanvasElement | undefined

  function schedule() {
    if (visible && !frame) frame = requestAnimationFrame(tick)
  }

  // Only L0 carries the mark. Rasterize the shared SVG once for both
  // renderers, leaving a plain metal face while loading or on failure.
  function loadMark() {
    const image = logo = new Image()
    image.onload = () => {
      const stamp = document.createElement('canvas')
      stamp.width = stamp.height = 256
      const context = stamp.getContext('2d')
      if (!context) return
      context.drawImage(image, 0, 0, stamp.width, stamp.height)
      imprint = stamp
      schedule()
    }
    image.src = logoUrl
  }

  function resize() {
    width = canvas.clientWidth
    height = canvas.clientHeight
    if (!width || !height) return
    // Limit fragment load on retina laptops, phones and full-width backdrops.
    ratio = Math.min(window.devicePixelRatio, width < 540 ? 2 : 1.65, Math.sqrt(1250000 / (width * height)))
    const target = gpu ? canvas : backup
    const w = Math.round(width * ratio), h = Math.round(height * ratio)
    if (target.width !== w || target.height !== h) {
      target.width = w
      target.height = h
    }
    onScroll()
    schedule()
  }

  function useBackup() {
    gpu?.dispose()
    gpu = undefined
    software = backup.getContext('2d')
    if (software) software.globalCompositeOperation = 'source-over'
    backup.hidden = false
    canvas.style.opacity = '0'
    resize()
  }

  function initialize() {
    try {
      const gl = canvas.getContext('webgl2', { antialias: true, alpha: true, powerPreference: 'low-power' })
      if (!gl) return useBackup()
      gpu = createRenderer(gl)
      canvas.style.opacity = ''
      backup.hidden = true
      software = null
      resize()
    } catch (error) {
      console.warn('Using software fractal projection.', error)
      useBackup()
    }
  }

  function onLoss(event: Event) {
    event.preventDefault()
    useBackup()
  }

  // The home and Why models are above the fold. Use the same rectangle
  // for animation progress and culling. Switching visible canvas layers
  // can produce stale intersection notifications on WebKit.
  function onScroll() {
    const wasVisible = visible
    const rect = canvas.getBoundingClientRect()
    visible = !document.hidden && rect.bottom > 0 && rect.top < window.innerHeight
    if (!visible) {
      cancelAnimationFrame(frame)
      frame = last = 0
      return
    }
    if (height && !settings.paused) scroll = ease(clamp((66 - rect.top) / (height * .69)))
    if (!settings.paused || !wasVisible) schedule()
  }

  function tick(now: number) {
    frame = 0
    if (!width || !height || !visible || document.hidden) return
    const moving = !settings.paused
    const interactive = drag || transition < 1 || entrance < 1 || Math.abs(velocity) > .05
    const interval = !gpu ? 42 : interactive && level < 3 ? 15 : 32
    if (moving && last && now - last < interval - 1) return schedule()
    const dt = last ? Math.min(.06, (now - last) / 1000) : 0
    last = now
    const damping = moving ? 1 - Math.exp(-dt * 9) : 1

    if (moving) {
      time += dt
      progress += (scroll - progress) * damping
      entrance = Math.min(1, entrance + dt / 1.25)
      transition = Math.min(1, transition + dt / .95)
      if (!drag) {
        aimX += velocity * dt
        velocity *= Math.exp(-dt * 5)
      }
    } else {
      entrance = transition = 1
      progress = velocity = 0
    }
    yaw += (aimX - yaw) * damping
    pitch += (aimY - pitch) * damping
    spread += (Number(settings.expanded) - spread) * damping
    if (transition >= .42) level = settings.level

    const change = transition < .42 ? transition / .42 : (1 - transition) / .58
    const burst = Math.max(ease(change), (1 - entrance) ** 3 * .64)
    const pose: SceneFrame = {
      level, time,
      yaw: .63 + yaw + .29 * Math.sin(time * .28) + progress * 1.24 - burst * .58,
      pitch: .44 + pitch + .095 * Math.sin(time * .41) - progress * .34,
      roll: -.145 + .095 * Math.sin(time * .33) + progress * .38,
      spread: (ambient ? .22 : spread) + progress * 1.07,
      burst: clamp(burst + progress ** 1.65),
    }
    if (level === 0 && !logo) loadMark()
    if (gpu) {
      gpu.draw(pose, imprint)
      // Keep the last frame visible when WebKit suspends an idle WebGL
      // layer. Copy synchronously, before the browser discards its buffer.
      if (!moving) {
        const still = backup.getContext('2d')
        if (still) {
          if (backup.width !== canvas.width) backup.width = canvas.width
          if (backup.height !== canvas.height) backup.height = canvas.height
          still.setTransform(1, 0, 0, 1, 0, 0)
          still.globalCompositeOperation = 'copy'
          still.drawImage(canvas, 0, 0)
          backup.hidden = false
          canvas.style.opacity = '0'
        }
      } else if (!backup.hidden) {
        backup.hidden = true
        canvas.style.opacity = ''
      }
    } else if (software) {
      software.setTransform(ratio, 0, 0, ratio, 0, 0)
      software.clearRect(0, 0, width, height)
      drawStructure(software, width, height, pose, imprint)
    }
    // Fallback and background artwork only repaint on interaction.
    const settling = Math.abs(yaw - aimX) + Math.abs(pitch - aimY)
      + Math.abs(scroll - progress) + Math.abs(spread - Number(settings.expanded))
    if (moving && ((gpu && !ambient) || interactive || settling > .001)) schedule()
    else last = 0
  }

  function down(e: PointerEvent) {
    if (!e.isPrimary || e.button !== 0) return
    onScroll()
    canvas.setPointerCapture(e.pointerId)
    velocity = 0
    drag = { id: e.pointerId, x: e.clientX, y: e.clientY, at: e.timeStamp }
    schedule()
  }
  function move(e: PointerEvent) {
    if (drag && e.pointerId === drag.id) {
      const unit = 5 / Math.min(width, height)
      const dx = (drag.x - e.clientX) * unit
      aimX += dx
      aimY = clamp(aimY + (e.clientY - drag.y) * unit, -1.83, 1)
      velocity = clamp(dx * 1000 / Math.max(8, e.timeStamp - drag.at), -4, 4)
      drag.x = e.clientX
      drag.y = e.clientY
      drag.at = e.timeStamp
    } else if (!settings.paused && !drag && e.pointerType === 'mouse') {
      // Parallax layers over the chosen angle rather than undoing a drag.
      const x = e.offsetX / width, y = e.offsetY / height
      aimX += (x - hoverX) * .32
      aimY += (y - hoverY) * .2
      hoverX = x
      hoverY = y
    } else return
    schedule()
  }
  let hoverX = .5, hoverY = .5
  function up(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return
    if (e.type === 'pointercancel' || e.timeStamp - drag.at > 70) velocity = 0
    drag = null
    schedule()
  }
  function reset() {
    yaw = Math.atan2(Math.sin(yaw), Math.cos(yaw))
    aimX = aimY = velocity = 0
    hoverX = hoverY = .5
    schedule()
  }

  const resizeObserver = new ResizeObserver(resize)
  resizeObserver.observe(canvas)
  document.addEventListener('visibilitychange', onScroll)
  window.addEventListener('resize', resize)
  window.addEventListener('scroll', onScroll, { passive: true })
  canvas.addEventListener('webglcontextlost', onLoss)
  canvas.addEventListener('webglcontextrestored', initialize)
  if (!ambient) {
    canvas.addEventListener('pointerdown', down)
    canvas.addEventListener('pointermove', move)
    canvas.addEventListener('lostpointercapture', up)
    canvas.addEventListener('pointercancel', up)
  }
  initialize()

  return {
    update(next: Settings) {
      if (settings.level !== next.level) transition = 0
      settings = next
      onScroll()
      schedule()
    },
    rotate(dx: number, dy: number) {
      onScroll()
      aimX += dx
      aimY = clamp(aimY + dy, -1.83, 1)
      velocity = 0
      schedule()
    },
    reset,
    destroy() {
      visible = false
      if (logo) logo.onload = null
      cancelAnimationFrame(frame)
      resizeObserver.disconnect()
      document.removeEventListener('visibilitychange', onScroll)
      window.removeEventListener('resize', resize)
      window.removeEventListener('scroll', onScroll)
      canvas.removeEventListener('webglcontextlost', onLoss)
      canvas.removeEventListener('webglcontextrestored', initialize)
      canvas.removeEventListener('pointerdown', down)
      canvas.removeEventListener('pointermove', move)
      canvas.removeEventListener('lostpointercapture', up)
      canvas.removeEventListener('pointercancel', up)
      gpu?.dispose()
    },
  }
}
