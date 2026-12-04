<script setup lang="ts">
import type { EChartsOption } from 'echarts'
import VChart from 'vue-echarts'

import '@/lib/chart'

withDefaults(
  defineProps<{
    option: EChartsOption
    height?: number
    empty?: boolean
    emptyText?: string
  }>(),
  { height: 340, empty: false, emptyText: '暂无可绘制的数据' },
)
</script>

<template>
  <div class="relative w-full" :style="{ height: `${height}px` }">
    <VChart v-if="!empty" :option="option" autoresize class="h-full w-full" />
    <div
      v-else
      class="grid h-full w-full place-items-center rounded-card border border-dashed border-line bg-canvas/40 text-[12.5px] text-ink-mute"
    >
      {{ emptyText }}
    </div>
  </div>
</template>
