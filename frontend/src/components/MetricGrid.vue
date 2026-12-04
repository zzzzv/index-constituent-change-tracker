<script setup lang="ts">
import type { Tone } from '@/lib/format'

export interface MetricItem {
  label: string
  value: string
  hint?: string
  tone?: Tone | 'brand'
}

const props = withDefaults(defineProps<{ items: MetricItem[]; columns?: number }>(), {
  columns: 0,
})

function valueClass(item: MetricItem): string {
  if (item.tone === 'brand') return 'text-brand'
  if (item.tone === 'up') return 'text-up'
  if (item.tone === 'down') return 'text-down'
  return 'text-ink'
}
</script>

<template>
  <div
    class="grid gap-px overflow-hidden rounded-card border border-line bg-line"
    :style="{
      gridTemplateColumns: `repeat(${props.columns || items.length}, minmax(0, 1fr))`,
    }"
  >
    <div v-for="item in items" :key="item.label" class="bg-surface px-4 py-3">
      <p class="label">{{ item.label }}</p>
      <p class="num mt-1 text-[17px] font-semibold tracking-tight" :class="valueClass(item)">
        {{ item.value }}
      </p>
      <p v-if="item.hint" class="mt-0.5 text-[11px] text-ink-mute">{{ item.hint }}</p>
    </div>
  </div>
</template>
