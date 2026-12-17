<script setup lang="ts">
import { withBase } from 'vitepress'

withDefaults(defineProps<{ size?: number; inverse?: boolean }>(), { size: 28 })
</script>

<template>
  <img
    :width="size"
    :height="size"
    :src="withBase(inverse ? '/mark-light.svg' : '/logo.svg')"
    alt=""
  />
</template>
