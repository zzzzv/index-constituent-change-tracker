<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'

import IndexCard from '@/components/IndexCard.vue'
import WarningBar from '@/components/WarningBar.vue'
import type { IndexEntry, IndexData, Manifest } from '@/data/decode'
import { loadCalendar, loadIndex, loadManifest } from '@/data/decode'
import { fmtDateTime, fmtDate, fmtInt } from '@/lib/format'
import { indexValue, lastIndexOfYearBefore } from '@/lib/series'

interface CardData {
  entry: IndexEntry
  close: number | null
  change: number | null
  ytd: number | null
  lastEvent: number | null
  lastEventLabel: string
}

interface IndexGroup {
  family: string
  caption: string
  eventCount: number
  cards: CardData[]
}

/** 分组副标题，仅作展示；没有登记的系列留空即可。 */
const FAMILY_CAPTIONS: Record<string, string> = {
  恒生指数系列: 'Hang Seng Indexes',
  中证指数系列: 'China Securities Index',
}

const manifest = ref<Manifest | null>(null)
const cards = ref<CardData[]>([])
const error = ref('')
const loading = ref(true)

const eventTotal = computed(() => cards.value.reduce((sum, card) => sum + card.entry.eventCount, 0))
const asOf = computed(() => (manifest.value ? fmtDate(manifest.value.asOf) : '—'))
const generatedAt = computed(() => (manifest.value ? fmtDateTime(manifest.value.generatedAt) : '—'))

/** 有 family 就照用；旧数据集缺字段时按代码前缀兜底，避免全部挤进未知分组。 */
function familyOf(entry: IndexEntry): string {
  if (entry.family) return entry.family
  return entry.code.startsWith('HS') ? '恒生指数系列' : '其他指数'
}

const groups = computed<IndexGroup[]>(() => {
  const byFamily = new Map<string, CardData[]>()
  for (const card of cards.value) {
    const family = familyOf(card.entry)
    const list = byFamily.get(family)
    if (list) list.push(card)
    else byFamily.set(family, [card])
  }
  // Map 保留首次出现的顺序，即 manifest 里指数定义的顺序。
  return [...byFamily].map(([family, list]) => ({
    family,
    caption: FAMILY_CAPTIONS[family] ?? '',
    eventCount: list.reduce((sum, card) => sum + card.entry.eventCount, 0),
    cards: list,
  }))
})

function lastEventOf(data: IndexData, today: number) {
  const past = data.events.filter((event) => event.effectiveDate <= today)
  const event = past.length ? past[past.length - 1] : data.events[data.events.length - 1]
  if (!event) return { date: null as number | null, label: '' }
  const label =
    event.kind === 'thematic'
      ? '主题调整'
      : event.kind === 'semi-annual'
        ? '定期调样'
        : event.kind === 'adhoc'
          ? '临时调整'
          : event.added.length || event.removed.length
            ? '季度检讨'
            : '仅权重重估'
  // 还没有已生效的事件时，展示的是待生效名单，避免被读成“最近调整”。
  const pending = past.length === 0 && event.effectiveDate > today
  return { date: event.effectiveDate, label: pending ? '待生效调样' : label }
}

onMounted(async () => {
  try {
    const m = await loadManifest()
    const calendar = await loadCalendar(m)
    const indices = await Promise.all(m.indices.map((entry) => loadIndex(entry)))
    const last = calendar.length - 1
    const yearStart = lastIndexOfYearBefore(calendar, Math.floor(m.asOf / 10000))

    cards.value = m.indices.map((entry, idx) => {
      const data = indices[idx]
      const close = indexValue(data.bars.close, data.bars.start, last)
      const prev = indexValue(data.bars.close, data.bars.start, last - 1)
      const yearBase = yearStart >= 0 ? indexValue(data.bars.close, data.bars.start, yearStart) : null
      const event = lastEventOf(data, m.asOf)
      return {
        entry,
        close,
        change: close && prev ? close / prev - 1 : null,
        ytd: close && yearBase ? close / yearBase - 1 : null,
        lastEvent: event.date,
        lastEventLabel: event.label,
      }
    })
    manifest.value = m
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err)
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="space-y-6">
    <section class="card relative overflow-hidden p-6 sm:p-8">
      <div
        class="pointer-events-none absolute -right-24 -top-28 h-64 w-64 rounded-full bg-brand/[0.07] blur-2xl"
      />
      <div class="relative max-w-3xl">
        <p class="label text-brand">Index Constituent Changes</p>
        <h1 class="mt-2 text-[26px] font-semibold tracking-tight sm:text-[30px]">
          指数成分调整研究
        </h1>
        <div class="mt-4 flex flex-wrap items-center gap-2 text-[12px]">
          <span class="rounded-full bg-brand-soft px-3 py-1 font-medium text-brand">
            覆盖 {{ manifest?.indices.length ?? 5 }} 个指数
          </span>
          <span class="rounded-full bg-canvas px-3 py-1 font-medium text-ink-soft">
            {{ fmtDate(manifest?.start) }} 起 · {{ fmtInt(eventTotal) }} 次调整
          </span>
          <span class="rounded-full bg-canvas px-3 py-1 font-medium text-ink-soft">
            数据截至 {{ asOf }}
          </span>
        </div>
      </div>
    </section>

    <WarningBar v-if="manifest?.warnings?.length" :warnings="manifest.warnings" />

    <div
      v-if="error"
      class="rounded-card border border-up/30 bg-up/[0.05] px-4 py-6 text-[13px] text-up"
    >
      <p class="font-semibold">数据加载失败</p>
      <p class="mt-1 break-words text-up/80">{{ error }}</p>
      <p class="mt-2 text-[12px] text-ink-mute">
        请确认已运行 <code class="rounded bg-white px-1 py-0.5 font-mono">ict build</code>
        生成数据集（默认输出到 <code class="rounded bg-white px-1 py-0.5 font-mono">frontend/public/data</code>）。
      </p>
    </div>

    <div v-else-if="loading" class="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
      <div v-for="i in 5" :key="i" class="card h-[196px] animate-pulse bg-white/70" />
    </div>

    <div v-else class="space-y-8">
      <section v-for="group in groups" :key="group.family" class="space-y-3.5">
        <div class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 border-b border-line pb-2.5">
          <div class="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
            <h2 class="text-[16px] font-semibold tracking-tight">{{ group.family }}</h2>
            <span v-if="group.caption" class="text-[11.5px] tracking-wide text-ink-mute">
              {{ group.caption }}
            </span>
          </div>
          <span class="text-[11.5px] text-ink-mute">
            {{ group.cards.length }} 个指数 · {{ fmtInt(group.eventCount) }} 次调整
          </span>
        </div>

        <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          <IndexCard
            v-for="card in group.cards"
            :key="card.entry.code"
            :entry="card.entry"
            :close="card.close"
            :change="card.change"
            :ytd="card.ytd"
            :last-event="card.lastEvent"
            :last-event-label="card.lastEventLabel"
          />
        </div>
      </section>
    </div>

    <section class="grid gap-4 md:grid-cols-3">
      <div class="card p-5">
        <p class="label text-brand">01 · 冻结指数成份</p>
        <h3 class="mt-1.5 text-[14px] font-semibold">假如调整没有发生</h3>
        <p class="mt-1 text-[12.5px] leading-relaxed text-ink-soft">
          锁定检讨前的官方权重，从生效日前一交易日收盘起不再换股，只随股价漂移，与真实指数对比走势。
        </p>
      </div>
      <div class="card p-5">
        <p class="label text-brand">02 · 事件成分</p>
        <h3 class="mt-1.5 text-[14px] font-semibold">调入与调出的后续表现</h3>
        <p class="mt-1 text-[12.5px] leading-relaxed text-ink-soft">
          每只成分从生效前收盘归一化，等权或按官方权重成组，与指数比较不同期限的收益。
        </p>
      </div>
      <div class="card p-5">
        <p class="label text-brand">03 · 口径</p>
        <h3 class="mt-1.5 text-[14px] font-semibold">价格指数 · 不含股息</h3>
        <p class="mt-1 text-[12.5px] leading-relaxed text-ink-soft">
          基准与模拟都使用价格收益；个股可切换含股息口径。拆股按复权比率跳变修正。
        </p>
      </div>
    </section>

    <p v-if="manifest" class="text-right text-[11.5px] text-ink-mute">
      数据集生成于 {{ generatedAt }}（北京时间） · 行情截至 {{ asOf }} · 数据采集自网络，可能不准确。
    </p>
  </div>
</template>
