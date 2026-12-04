<script setup lang="ts">
import type { Tone } from '@/lib/format'

export interface MetricItem {
  label: string
  value: string
  hint?: string
  /** 附加一行次要数字：label 弱色，value 用强调色；muted 用于“无数据”这类空值。 */
  extra?: { label: string; value: string; muted?: boolean }
  tone?: Tone | 'brand'
}

const props = withDefaults(defineProps<{ items: MetricItem[]; columns?: number }>(), {
  columns: 0,
})

function valueClass(item: MetricItem): string {
  if (item.tone === 'brand') return 'text-brand'
  if (item.tone === 'up') return 'text-up'
  if (item.tone === 'down') return 'text-down'
  return 'text-brand-deep'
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
      <p v-if="item.extra" class="num mt-0.5 text-[11.5px] font-medium text-ink-soft">
        {{ item.extra.label }}
        <span
          class="font-semibold"
          :class="item.extra.muted ? 'text-ink-mute' : 'text-brand-deep'"
        >
          {{ item.extra.value }}
        </span>
      </p>
      <p v-if="item.hint" class="mt-0.5 text-[11px] text-ink-mute">{{ item.hint }}</p>
    </div>
  </div>
</template>
