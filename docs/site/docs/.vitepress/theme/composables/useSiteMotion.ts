import { computed, inject, onMounted, onUnmounted, provide, ref, watch, type InjectionKey } from 'vue'

// Keep the same key across hot updates of the motion provider and its children.
const motionKey: InjectionKey<ReturnType<typeof provideSiteMotion>> = Symbol.for('fractalmind.site.motion')
const storageKey = 'fractalmind.site.pause'

export function provideSiteMotion() {
  const page = ref<HTMLElement>()
  const reduced = ref(false)
  const manual = ref(false)
  const paused = computed(() => reduced.value || manual.value)
  let cleanup: (() => void) | undefined

  // Resuming motion should never replay entrances for content already in view.
  watch(paused, isPaused => {
    if (!isPaused || !page.value) return
    page.value.setAttribute('data-skip-intro', '')
    page.value.querySelectorAll('[data-reveal].entered').forEach(el => el.classList.remove('entered'))
  })

  function toggle() {
    manual.value = !manual.value
    try { localStorage.setItem(storageKey, String(manual.value)) } catch { /* Private mode */ }
  }

  onMounted(() => {
    const preference = matchMedia('(prefers-reduced-motion: reduce)')
    const sync = () => { reduced.value = preference.matches }
    sync()
    preference.addEventListener('change', sync)
    try { manual.value = localStorage.getItem(storageKey) === 'true' } catch { /* Private mode */ }

    // Only loop signals while visible. Section entrances run just once, and
    // content stays readable even when the observer or animation is unavailable.
    const observer = new IntersectionObserver(entries => {
      for (const { target, isIntersecting } of entries) {
        if (target.hasAttribute('data-flow')) {
          target.classList.toggle('in-view', isIntersecting)
        } else if (isIntersecting) {
          if (!paused.value) target.classList.add('entered')
          observer.unobserve(target)
        }
      }
    })
    page.value?.querySelectorAll('[data-flow], [data-reveal]').forEach(el => observer.observe(el))
    cleanup = () => {
      preference.removeEventListener('change', sync)
      observer.disconnect()
    }
  })
  onUnmounted(() => cleanup?.())
  const state = { page, paused, reduced, toggle }
  provide(motionKey, state)
  return state
}

export function useSiteMotion() {
  return inject(motionKey)!
}
