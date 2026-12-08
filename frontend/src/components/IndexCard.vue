<script setup lang="ts">
import type { IndexEntry } from '@/data/decode'
import { fmtDate, fmtPctSigned, fmtPrice, toneClass, toneBg } from '@/lib/format'

defineProps<{
  entry: IndexEntry
  close: number | null
  change: number | null
  ytd: number | null
  lastEvent: number | null
  lastEventLabel: string
}>()
</script>

<template>
  <RouterLink
    :to="`/index/${entry.code}`"
    class="card card-hover group flex flex-col gap-4 p-5"
  >
    <div class="flex items-start justify-between gap-3">
      <div class="min-w-0">
        <div class="flex items-center gap-2">
          <h3 class="truncate text-[15px] font-semibold tracking-tight">{{ entry.name }}</h3>
          <span
            class="shrink-0 rounded-full px-1.5 py-0.5 text-[10.5px] font-semibold"
            :class="entry.hasWeights ? 'bg-brand-soft text-brand' : 'bg-canvas text-ink-mute'"
          >
            {{ entry.hasWeights ? '冻结成份' : entry.eventCount ? '仅成分' : '仅行情' }}
          </span>
        </div>
        <p class="mt-0.5 font-mono text-[11.5px] uppercase tracking-wide text-ink-mute">
          {{ entry.code }}
        </p>
      </div>
      <span
        class="grid h-8 w-8 shrink-0 place-items-center rounded-full border border-line text-ink-mute transition-colors group-hover:border-brand/30 group-hover:text-brand"
      >
        <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
          <path d="M3 8h9M8.5 4.5 12 8l-3.5 3.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </span>
    </div>

    <div class="flex items-end gap-3">
      <span class="num text-[26px] font-semibold leading-none tracking-tight">
        {{ fmtPrice(close) }}
      </span>
      <span
        class="num mb-0.5 rounded-full px-2 py-0.5 text-[11.5px] font-semibold"
        :class="toneBg(change)"
      >
        {{ fmtPctSigned(change) }}
      </span>
    </div>

    <div class="hairline" />

    <dl class="grid grid-cols-2 gap-3 text-[12px]">
      <div>
        <dt class="label">年初至今</dt>
        <dd class="num mt-1 font-semibold" :class="toneClass(ytd)">{{ fmtPctSigned(ytd) }}</dd>
      </div>
      <div class="text-right">
        <dt class="label">最近调整</dt>
        <dd class="mt-1 font-medium text-ink-soft">
          {{ lastEvent ? fmtDate(lastEvent) : '—' }}
          <span v-if="lastEvent" class="text-ink-mute">· {{ lastEventLabel }}</span>
        </dd>
      </div>
    </dl>
  </RouterLink>
</template>
