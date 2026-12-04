<script setup lang="ts">
import type { MemberPerformance } from '@/lib/analysis'
import { HORIZONS } from '@/lib/analysis'
import { fmtPct, fmtPctSigned, fmtWeight, toneClass } from '@/lib/format'

defineProps<{
  rows: MemberPerformance[]
  showWeight?: boolean
}>()
</script>

<template>
  <div class="overflow-x-auto scroll-thin">
    <table class="w-full min-w-[720px] border-collapse">
      <thead>
        <tr class="border-b border-line">
          <th class="table-head pl-1">成分</th>
          <th v-if="showWeight" class="table-head text-right">权重</th>
          <th v-for="horizon in HORIZONS" :key="horizon.label" class="table-head text-right">
            {{ horizon.label }}
          </th>
          <th class="table-head text-right">至今超额</th>
          <th class="table-head text-right">最大回撤</th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="row in rows"
          :key="row.code"
          class="border-b border-line/60 transition-colors last:border-0 hover:bg-canvas/60"
        >
          <td class="table-cell pl-1">
            <div class="flex items-center gap-2">
              <span
                class="h-1.5 w-1.5 shrink-0 rounded-full"
                :class="row.dead ? 'bg-ink-mute/50' : 'bg-brand/70'"
              />
              <div class="min-w-0">
                <p class="truncate font-medium text-ink">{{ row.name || row.code }}</p>
                <p class="font-mono text-[11px] text-ink-mute">
                  {{ row.code }}
                  <span v-if="row.dead" class="ml-1 font-sans text-ink-mute">· 行情已中止</span>
                </p>
              </div>
            </div>
          </td>
          <td v-if="showWeight" class="table-cell num text-right">
            {{ row.officialWeight === null ? '等权' : fmtWeight(row.officialWeight) }}
          </td>
          <td
            v-for="horizon in HORIZONS"
            :key="horizon.label"
            class="table-cell num text-right"
            :class="toneClass(row.horizons[horizon.label])"
          >
            {{ fmtPctSigned(row.horizons[horizon.label]) }}
          </td>
          <td class="table-cell num text-right" :class="toneClass(row.excessSince)">
            {{ fmtPctSigned(row.excessSince) }}
          </td>
          <td class="table-cell num text-right text-ink-soft">{{ fmtPct(row.maxDrawdown) }}</td>
        </tr>
        <tr v-if="rows.length === 0">
          <td :colspan="showWeight ? HORIZONS.length + 4 : HORIZONS.length + 3" class="table-cell text-center text-ink-mute">
            本次调整没有可计算的成分（缺少行情或没有调入调出）。
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
