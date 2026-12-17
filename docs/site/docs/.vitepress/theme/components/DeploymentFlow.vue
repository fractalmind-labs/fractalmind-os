<script setup lang="ts">
import { shallowRef } from 'vue'

const routes = [
  {
    label: 'Agent task',
    input: 'Signed intent, cancel or pause',
    handler: 'agent-manager',
    detail: 'The local runtime adapter delivers tasks to agents in tmux. Today envd launches agent-manager for observation only.',
  },
  {
    label: 'Message',
    input: 'Conversation or pause',
    handler: 'fractalbot',
    detail: 'The planned channel plugin connects envd to fractalbot. Chat platforms can already reach fractalbot directly. The local adapter delivers messages to the agent.',
  },
  {
    label: 'File task',
    input: 'Signed file task',
    handler: 'native-file-agent',
    detail: 'Bounded file tools work on one to three explicit text-file goals in the agent workspace. Today the handler runs inside envd.',
  },
  {
    label: 'Desktop',
    input: 'Remote desktop request',
    handler: 'envd-desktop',
    detail: 'envd supervises a separate desktop process. After authorization, WebRTC carries media directly between the App and the host.',
  },
]
const active = shallowRef(routes[0])
</script>

<template>
  <figure class="flow">
    <figcaption>Request path in the target deployment</figcaption>
    <div class="routes" role="group" aria-label="Choose a request type">
      <button v-for="route in routes" :key="route.label" type="button"
        :aria-pressed="route === active" @click="active = route">{{ route.label }}</button>
    </div>
    <div class="path" aria-live="polite" aria-atomic="true">
      <div class="step"><strong>FractalMind App</strong>{{ active.input }}</div>
      <div class="step"><strong>Coordinator or relay</strong>The nearest node routes the request to the host.</div>
      <div class="step"><strong>envd</strong>The host checks permissions against the protocol ledger and dispatches the request. Signed intents also require a reservation and a receipt.</div>
      <div class="step"><strong>{{ active.handler }}</strong>{{ active.detail }}</div>
    </div>
  </figure>
</template>

<style scoped>
.flow {
  margin: 24px 0;
  padding: clamp(16px, 3vw, 28px);
  border: 1px solid var(--vp-c-divider);
  border-radius: 10px;
  background: var(--vp-c-bg-elv);
}
figcaption {
  color: var(--vp-c-brand-1);
  font: 500 12px/1.5 var(--vp-font-family-mono);
  letter-spacing: .1em;
  text-transform: uppercase;
}
.routes {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 104px), 1fr));
  margin: 14px 0 24px;
  gap: 6px;
}
.routes button {
  border: 1px solid var(--vp-c-divider);
  border-radius: 6px;
  padding: 8px 2px;
  font: 550 14px/1.4 var(--vp-font-family-base);
}
.routes button:hover, .routes button:focus-visible { border-color: var(--vp-c-brand-1); }
.routes button[aria-pressed="true"] {
  background: var(--vp-c-text-1);
  color: var(--vp-c-bg);
  border-color: transparent;
}
.step {
  position: relative;
  padding-left: 26px;
  color: var(--vp-c-text-2);
  font-size: 14px;
  line-height: 1.55;
}
.step strong { display: block; font-size: 16px; color: var(--vp-c-text-1); }
.step:not(:last-child) { padding-bottom: 18px; }
.step::before {
  content: '';
  position: absolute;
  top: 8px;
  left: 2px;
  width: 9px;
  height: 9px;
  background: var(--fs-orange);
  transform: rotate(45deg);
  border-radius: 1px;
}
.step:not(:last-child)::after {
  content: '';
  position: absolute;
  top: 21px;
  bottom: -4px;
  left: 6px;
  border-left: 1px solid var(--vp-c-divider);
}
</style>
