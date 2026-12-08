<script setup lang="ts">
import type { EChartsOption } from 'echarts'
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'

import ChartPanel from '@/components/ChartPanel.vue'
import MetricGrid from '@/components/MetricGrid.vue'
import type { MetricItem } from '@/components/MetricGrid.vue'
import PerformanceTable from '@/components/PerformanceTable.vue'
import WarningBar from '@/components/WarningBar.vue'
import type { Event, Fund, FundsData, IndexData, IndexEntry, Manifest, StocksData } from '@/data/decode'
import { loadCalendar, loadFunds, loadIndex, loadManifest, loadStocks } from '@/data/decode'
import type { EventPerformanceResult, GroupPerformance, MemberPerformance } from '@/lib/analysis'
import { HORIZONS, analyzeEventPerformance, simulateCounterfactual } from '@/lib/analysis'
import {
  axisLabelStyle,
  crosshair,
  gridBase,
  palette,
  seriesColors,
  tooltipStyle,
} from '@/lib/chart'
import {
  dateToIso,
  fmtBps,
  fmtDate,
  fmtInt,
  fmtPct,
  fmtPctSigned,
  fmtPrice,
  fmtWeight,
  shortDate,
  toneClass,
} from '@/lib/format'
import { indexValue, lastIndexOfYearBefore } from '@/lib/series'

const route = useRoute()
const code = computed(() => String(route.params.code ?? '').toUpperCase())

const manifest = ref<Manifest | null>(null)
const calendar = ref<number[]>([])
const indexData = ref<IndexData | null>(null)
const stocks = ref<StocksData | null>(null)
const funds = ref<FundsData | null>(null)
const error = ref('')
const loading = ref(true)
const stocksLoading = ref(false)
const fundsLoading = ref(false)
const fundsError = ref('')

const tab = ref<'counterfactual' | 'events' | 'funds'>('counterfactual')
const selectedId = ref<string | null>(null)
const expandedId = ref<string | null>(null)
const field = ref<'price' | 'total'>('price')
const weighting = ref<'equal' | 'weighted'>('equal')
const memberSide = ref<'added' | 'removed'>('added')
const chartMode = ref<'group' | 'members'>('group')

const entry = computed<IndexEntry | undefined>(() =>
  manifest.value?.indices.find((item) => item.code === code.value),
)

const asOf = computed(() => manifest.value?.asOf ?? 0)

const last = computed(() => calendar.value.length - 1)
const close = computed(() => {
  if (!indexData.value || last.value < 0) return null
  return indexValue(indexData.value.bars.close, indexData.value.bars.start, last.value)
})
const prevClose = computed(() => {
  if (!indexData.value || last.value < 1) return null
  return indexValue(indexData.value.bars.close, indexData.value.bars.start, last.value - 1)
})
const dayChange = computed(() =>
  close.value && prevClose.value ? close.value / prevClose.value - 1 : null,
)
const ytd = computed(() => {
  if (!indexData.value || !asOf.value) return null
  const baseIndex = lastIndexOfYearBefore(calendar.value, Math.floor(asOf.value / 10000))
  const base =
    baseIndex >= 0
      ? indexValue(indexData.value.bars.close, indexData.value.bars.start, baseIndex)
      : null
  return close.value && base ? close.value / base - 1 : null
})

const events = computed(() => {
  const list = indexData.value?.events ?? []
  return [...list].sort((a, b) => b.effectiveDate - a.effectiveDate)
})

const eventList = computed(() => {
  if (tab.value === 'counterfactual') {
    return events.value.filter(
      (event) => event.kind === 'quarterly' && event.before && Object.keys(event.before.weights).length > 0,
    )
  }
  return events.value
})

const selectedEvent = computed<Event | null>(() => {
  const list = eventList.value
  const explicit = list.find((event) => event.id === selectedId.value)
  if (explicit) return explicit
  return list.find((event) => event.effectiveDate <= asOf.value) ?? list[0] ?? null
})

const fundFilter = ref<'all' | 'hk' | 'etf' | 'of'>('all')

const indexFunds = computed<Fund[]>(() => funds.value?.indices[code.value] ?? [])

const fundRows = computed<Fund[]>(() => {
  const list = indexFunds.value.filter((fund) => {
    if (fundFilter.value === 'hk') return fund.market === 'hk'
    if (fundFilter.value === 'etf') return fund.market === 'sh' || fund.market === 'sz'
    if (fundFilter.value === 'of') return fund.market === 'of'
    return true
  })
  return [...list].sort((a, b) => {
    const ah = a.market === 'hk' ? 1 : 0
    const bh = b.market === 'hk' ? 1 : 0
    if (ah !== bh) return ah - bh
    return (b.size ?? -1) - (a.size ?? -1) || a.code.localeCompare(b.code)
  })
})

const fundSummary = computed(() => {
  const all = indexFunds.value
  const onshore = all.filter((fund) => fund.market === 'sh' || fund.market === 'sz').length
  const offExchange = all.filter((fund) => fund.market === 'of').length
  const hk = all.filter((fund) => fund.market === 'hk').length
  return { total: all.length, onshore, offExchange, hk }
})

const fundMetrics = computed<MetricItem[]>(() => {
  const summary = fundSummary.value
  const all = indexFunds.value
  const hk = all.filter((fund) => fund.market === 'hk')
  const onshore = all.filter((fund) => fund.market === 'sh' || fund.market === 'sz')
  const offExchange = all.filter((fund) => fund.market === 'of')
  return [
    {
      label: '挂钩基金',
      value: `${fmtInt(summary.total)} 只`,
      extra: sizeExtra(all),
      hint: '含场外联接份额',
    },
    {
      label: '港股 ETF',
      value: `${fmtInt(summary.hk)} 只`,
      extra: sizeExtra(hk),
      hint: '多柜台已合并',
    },
    {
      label: '内地场内',
      value: `${fmtInt(summary.onshore)} 只`,
      extra: sizeExtra(onshore),
      hint: 'ETF / LOF',
    },
    {
      label: '场外',
      value: `${fmtInt(summary.offExchange)} 只`,
      extra: sizeExtra(offExchange),
      hint: '联接与指数基金',
    },
  ]
})

/**
 * 规模累计只统计有规模的份额；有缺失时用 > 表示下限，
 * 全部缺失（如港股 ETF）直接写“无数据”。
 */
function fundSizeOf(list: Fund[]): { text: string; missing: boolean } {
  const known = list.filter((fund) => (fund.size ?? 0) > 0)
  if (!known.length) return { text: '无数据', missing: true }
  const total = known.reduce((sum, fund) => sum + (fund.size ?? 0), 0)
  const prefix = known.length < list.length ? '>' : ''
  return { text: `${prefix}${fmtPrice(total)} 亿`, missing: false }
}

function sizeExtra(list: Fund[]) {
  const { text, missing } = fundSizeOf(list)
  return { label: '规模累计', value: text, muted: missing }
}

function fundMarketLabel(fund: Fund): string {
  if (fund.market === 'hk') return '港股'
  if (fund.market === 'sh') return '上交所'
  if (fund.market === 'sz') return '深交所'
  return '场外'
}

function fundLink(fund: Fund): string {
  if (fund.market === 'hk') {
    return `https://www.etnet.com.hk/www/eng/etf/etf_detail.php?etfcode=${fund.code}`
  }
  return `https://fund.eastmoney.com/${fund.code}.html`
}

const counterfactual = computed(() => {
  if (tab.value !== 'counterfactual') return null
  const event = selectedEvent.value
  if (!event || !indexData.value || !stocks.value || !calendar.value.length) return null
  return simulateCounterfactual(
    event,
    calendar.value,
    indexData.value.bars.close,
    indexData.value.bars.start,
    stocks.value,
  )
})

const performance = computed<EventPerformanceResult | null>(() => {
  if (tab.value !== 'events') return null
  const event = selectedEvent.value
  if (!event || !indexData.value || !stocks.value || !calendar.value.length) return null
  return analyzeEventPerformance(
    event,
    calendar.value,
    indexData.value.bars.close,
    indexData.value.bars.start,
    stocks.value,
    field.value,
  )
})

const effectiveMemberSide = computed<'added' | 'removed'>(() => {
  if (!performance.value) return memberSide.value
  const added = performance.value.added.members.length
  const removed = performance.value.removed.members.length
  if (memberSide.value === 'added' && added === 0 && removed > 0) return 'removed'
  if (memberSide.value === 'removed' && removed === 0 && added > 0) return 'added'
  return memberSide.value
})

const activeGroup = computed<GroupPerformance | null>(() => {
  if (!performance.value) return null
  return effectiveMemberSide.value === 'added'
    ? performance.value.added
    : performance.value.removed
})

const activeGroupRows = computed(() => {
  const rows = activeGroup.value?.members ?? []
  return [...rows].sort((a, b) => (b.officialWeight ?? 0) - (a.officialWeight ?? 0) || b.sinceReturn - a.sinceReturn)
})

const groupLabel = computed(() => (effectiveMemberSide.value === 'added' ? '调入组合' : '调出组合'))

const eventWarnings = computed(() => {
  const messages: string[] = []
  if (selectedEvent.value?.effectiveInferred) {
    messages.push('该主题指数调整的生效日由公告日推导（公告后第三个周一），恒生未在旗舰公告中明确。')
  }
  if (counterfactual.value?.missing.length) {
    messages.push(`冻结指数成份有 ${counterfactual.value.missing.length} 只成分缺少计算日或基准日行情，已从组合剔除。`)
  }
  if (performance.value?.missing.length) {
    messages.push(`事件成分有 ${performance.value.missing.length} 只缺少基准日行情，已跳过。`)
  }
  return messages
})

const counterfactualMetrics = computed<MetricItem[]>(() => {
  const result = counterfactual.value
  if (!result?.metrics) return []
  const m = result.metrics
  return [
    {
      label: '冻结组合',
      value: fmtPctSigned(m.simulationReturn),
      hint: `B = ${fmtDate(result.baseDate)} 起`,
      tone: m.simulationReturn >= 0 ? 'up' : 'down',
    },
    {
      label: '真实指数',
      value: fmtPctSigned(m.benchmarkReturn),
      hint: `${result.days} 个交易日`,
      tone: m.benchmarkReturn >= 0 ? 'up' : 'down',
    },
    {
      label: '累计超额',
      value: fmtPctSigned(m.excess),
      hint: fmtBps(m.excess),
      tone: m.excess >= 0 ? 'up' : 'down',
    },
    {
      label: '年化超额',
      value: m.annualizedExcess === null ? '—' : fmtPctSigned(m.annualizedExcess),
      hint: '样本不足 20 日不年化',
      tone: m.annualizedExcess === null ? undefined : m.annualizedExcess >= 0 ? 'up' : 'down',
    },
    {
      label: '跟踪误差',
      value: m.trackingError === null ? '—' : fmtPct(m.trackingError),
      hint: '日超额收益年化波动',
    },
    {
      label: '最大回撤',
      value: fmtPct(m.maxDrawdownSimulation),
      hint: `指数 ${fmtPct(m.maxDrawdownBenchmark)}`,
    },
  ]
})

const horizonRows = computed(() => {
  const result = performance.value
  if (!result) return []
  const rows: { label: string; values: Record<string, number | null>; strong?: boolean }[] = []
  if (result.added.members.length) {
    rows.push({ label: '调入 · 等权', values: result.added.equalHorizons })
    if (result.added.weightedHorizons) {
      rows.push({ label: '调入 · 按权重', values: result.added.weightedHorizons, strong: true })
    }
  }
  if (result.removed.members.length) {
    rows.push({ label: '调出 · 等权', values: result.removed.equalHorizons })
    if (result.removed.weightedHorizons) {
      rows.push({ label: '调出 · 按权重', values: result.removed.weightedHorizons, strong: true })
    }
  }
  rows.push({ label: '指数', values: result.indexHorizons })
  return rows
})

function tooltipFormatter(labels: string[]) {
  return (params: unknown) => {
    const list = Array.isArray(params) ? params : [params]
    const first = list[0] as { dataIndex?: number } | undefined
    const idx = first?.dataIndex ?? 0
    const lines = list.map((raw) => {
      const item = raw as { marker?: string; seriesName?: string; value?: number }
      return `${item.marker ?? ''}${item.seriesName ?? ''} <b>${Number(item.value ?? 0).toFixed(2)}</b>`
    })
    return `<div style="font-size:12px;color:#0F172A">${labels[idx] ?? ''}<br/>${lines.join('<br/>')}</div>`
  }
}

const counterfactualOption = computed<EChartsOption>(() => {
  const result = counterfactual.value
  if (!result || result.dates.length === 0) return {}
  const labels = result.dates.map((date) => dateToIso(date))
  const axisLabels = result.dates.map((date) => shortDate(date))
  const showSlider = result.dates.length > 80
  return {
    animationDuration: 350,
    grid: { ...gridBase, top: 46, bottom: showSlider ? 44 : 8 },
    legend: {
      top: 4,
      right: 4,
      icon: 'roundRect',
      itemWidth: 10,
      itemHeight: 10,
      textStyle: { color: palette.soft, fontSize: 12 },
    },
    tooltip: {
      trigger: 'axis',
      ...tooltipStyle,
      ...crosshair,
      formatter: tooltipFormatter(axisLabels),
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: labels,
      axisLine: { lineStyle: { color: palette.line } },
      axisTick: { show: false },
      axisLabel: { ...axisLabelStyle, hideOverlap: true, formatter: (value: string) => value.slice(2) },
    },
    yAxis: {
      type: 'value',
      scale: true,
      splitLine: { lineStyle: { color: palette.line, type: 'dashed' } },
      axisLabel: { ...axisLabelStyle, formatter: (value: number) => value.toFixed(0) },
    },
    dataZoom: showSlider
      ? [
          { type: 'inside', start: 0, end: 100 },
          {
            type: 'slider',
            height: 16,
            bottom: 6,
            borderColor: 'transparent',
            backgroundColor: '#F1F5F9',
            fillerColor: 'rgba(43,108,246,0.12)',
            handleSize: '80%',
            showDetail: false,
          },
        ]
      : [{ type: 'inside', start: 0, end: 100 }],
    series: [
      {
        name: '冻结组合（事件前权重）',
        type: 'line',
        data: result.simulated,
        showSymbol: false,
        lineStyle: { width: 2.2, color: palette.simulation },
        itemStyle: { color: palette.simulation },
        emphasis: { focus: 'series' },
      },
      {
        name: '真实指数',
        type: 'line',
        data: result.benchmark,
        showSymbol: false,
        lineStyle: { width: 1.8, color: palette.benchmark, type: 'dashed' },
        itemStyle: { color: palette.benchmark },
        emphasis: { focus: 'series' },
      },
    ],
  }
})

const groupCurveOption = computed<EChartsOption>(() => {
  const result = performance.value
  if (!result || result.dates.length === 0) return {}
  const labels = result.dates.map((date) => dateToIso(date))
  const axisLabels = result.dates.map((date) => shortDate(date))
  const showSlider = result.dates.length > 80
  const series: NonNullable<EChartsOption['series']> = []
  if (result.added.equalCurve.length) {
    const curve =
      weighting.value === 'weighted' && result.added.weightedCurve
        ? result.added.weightedCurve
        : result.added.equalCurve
    series.push({
      name: '调入组合',
      type: 'line',
      data: curve,
      showSymbol: false,
      lineStyle: { width: 2.1, color: palette.added },
      itemStyle: { color: palette.added },
    })
  }
  if (result.removed.equalCurve.length) {
    const curve =
      weighting.value === 'weighted' && result.removed.weightedCurve
        ? result.removed.weightedCurve
        : result.removed.equalCurve
    series.push({
      name: '调出组合',
      type: 'line',
      data: curve,
      showSymbol: false,
      lineStyle: { width: 2.1, color: palette.removed },
      itemStyle: { color: palette.removed },
    })
  }
  series.push({
    name: '指数',
    type: 'line',
    data: result.indexCurve,
    showSymbol: false,
    lineStyle: { width: 1.6, color: palette.benchmark, type: 'dashed' },
    itemStyle: { color: palette.benchmark },
  })

  return {
    animationDuration: 350,
    grid: { ...gridBase, top: 46, bottom: showSlider ? 44 : 8 },
    legend: {
      top: 4,
      right: 4,
      icon: 'roundRect',
      itemWidth: 10,
      itemHeight: 10,
      textStyle: { color: palette.soft, fontSize: 12 },
    },
    tooltip: { trigger: 'axis', ...tooltipStyle, ...crosshair, formatter: tooltipFormatter(axisLabels) },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: labels,
      axisLine: { lineStyle: { color: palette.line } },
      axisTick: { show: false },
      axisLabel: { ...axisLabelStyle, hideOverlap: true, formatter: (value: string) => value.slice(2) },
    },
    yAxis: {
      type: 'value',
      scale: true,
      splitLine: { lineStyle: { color: palette.line, type: 'dashed' } },
      axisLabel: { ...axisLabelStyle, formatter: (value: number) => value.toFixed(0) },
    },
    dataZoom: showSlider
      ? [
          { type: 'inside', start: 0, end: 100 },
          {
            type: 'slider',
            height: 16,
            bottom: 6,
            borderColor: 'transparent',
            backgroundColor: '#F1F5F9',
            fillerColor: 'rgba(43,108,246,0.12)',
            handleSize: '80%',
            showDetail: false,
          },
        ]
      : [{ type: 'inside', start: 0, end: 100 }],
    series,
  }
})

const memberRows = computed(() => {
  const result = performance.value
  if (!result) return []
  const byWeight = (a: MemberPerformance, b: MemberPerformance) =>
    (b.officialWeight ?? 0) - (a.officialWeight ?? 0) || b.sinceReturn - a.sinceReturn
  return [
    ...result.added.members.map((row) => ({ row, side: 'added' as const })),
    ...result.removed.members.map((row) => ({ row, side: 'removed' as const })),
  ].sort((a, b) => byWeight(a.row, b.row))
})

const memberCurveOption = computed<EChartsOption>(() => {
  const result = performance.value
  if (!result || result.dates.length === 0) return {}
  const rows = memberRows.value
  const labels = result.dates.map((date) => dateToIso(date))
  const axisLabels = result.dates.map((date) => shortDate(date))
  const showSlider = result.dates.length > 80
  const series: NonNullable<EChartsOption['series']> = rows.map(({ row, side }, idx) => ({
    name: row.name || row.code,
    type: 'line',
    data: row.curve,
    showSymbol: false,
    lineStyle: {
      width: 1.4,
      color: seriesColors[idx % seriesColors.length],
      type: side === 'removed' ? 'dashed' : 'solid',
    },
    itemStyle: { color: seriesColors[idx % seriesColors.length] },
    emphasis: { focus: 'series' },
  }))
  series.push({
    name: '指数',
    type: 'line',
    data: result.indexCurve,
    showSymbol: false,
    lineStyle: { width: 2, color: palette.ink, type: 'dashed', opacity: 0.55 },
    itemStyle: { color: palette.ink },
    z: 3,
  })
  return {
    animationDuration: 300,
    grid: { ...gridBase, top: rows.length > 1 ? 58 : 42, bottom: showSlider ? 44 : 8 },
    legend: {
      type: 'scroll',
      top: 4,
      right: 4,
      icon: 'roundRect',
      itemWidth: 9,
      itemHeight: 9,
      textStyle: { color: palette.soft, fontSize: 11 },
      pageIconColor: palette.brand,
      pageTextStyle: { color: palette.axis, fontSize: 10 },
    },
    tooltip: { trigger: 'axis', ...tooltipStyle, ...crosshair, formatter: tooltipFormatter(axisLabels) },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: labels,
      axisLine: { lineStyle: { color: palette.line } },
      axisTick: { show: false },
      axisLabel: { ...axisLabelStyle, hideOverlap: true, formatter: (value: string) => value.slice(2) },
    },
    yAxis: {
      type: 'value',
      scale: true,
      splitLine: { lineStyle: { color: palette.line, type: 'dashed' } },
      axisLabel: { ...axisLabelStyle, formatter: (value: number) => value.toFixed(0) },
    },
    dataZoom: showSlider
      ? [
          { type: 'inside', start: 0, end: 100 },
          {
            type: 'slider',
            height: 16,
            bottom: 6,
            borderColor: 'transparent',
            backgroundColor: '#F1F5F9',
            fillerColor: 'rgba(43,108,246,0.12)',
            handleSize: '80%',
            showDetail: false,
          },
        ]
      : [{ type: 'inside', start: 0, end: 100 }],
    series,
  }
})

async function ensureStocks() {
  if (stocks.value || !manifest.value || stocksLoading.value) return
  stocksLoading.value = true
  try {
    stocks.value = await loadStocks(manifest.value)
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err)
  } finally {
    stocksLoading.value = false
  }
}

async function ensureFunds() {
  if (funds.value || !manifest.value || fundsLoading.value) return
  fundsLoading.value = true
  fundsError.value = ''
  try {
    funds.value = await loadFunds(manifest.value)
  } catch (err) {
    fundsError.value = err instanceof Error ? err.message : String(err)
  } finally {
    fundsLoading.value = false
  }
}

// 点击卡片：选中该事件，并展开/收起它的调整明细。
function toggleEvent(event: Event) {
  selectedId.value = event.id
  expandedId.value = expandedId.value === event.id ? null : event.id
}

function eventKindLabel(event: Event): string {
  if (event.kind === 'thematic') return '主题'
  if (event.kind === 'semi-annual') return '半年度'
  if (event.kind === 'adhoc') return '临时调整'
  return event.added.length || event.removed.length ? '季度' : '权重重估'
}

// 中证事件没有逐条公告可链，链接指向官网指数页（定期调样的样本文件也在该页）。
function eventSourceLabel(event: Event): string {
  if (event.kind === 'semi-annual') return '官方样本 ↗'
  if (event.kind === 'adhoc') return '官网页面 ↗'
  return '原始公告 ↗'
}

function eventKindClass(event: Event): string {
  if (event.kind === 'thematic' || event.kind === 'semi-annual') return 'bg-brand-soft text-brand'
  return event.added.length || event.removed.length ? 'bg-canvas text-ink-soft' : 'bg-canvas text-ink-mute'
}

watch([tab, selectedId], () => {
  if (tab.value === 'events') void ensureStocks()
  if (tab.value === 'funds') void ensureFunds()
})

onMounted(async () => {
  try {
    const m = await loadManifest()
    manifest.value = m
    const target = m.indices.find((item) => item.code === code.value)
    if (!target) {
      error.value = `未知指数代码 ${code.value}`
      return
    }
    calendar.value = await loadCalendar(m)
    indexData.value = await loadIndex(target)
    tab.value = target.hasWeights ? 'counterfactual' : 'events'
    expandedId.value = selectedEvent.value?.id ?? null
    await ensureStocks()
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err)
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="space-y-5">
    <div v-if="error && !indexData" class="card px-6 py-10 text-center">
      <p class="text-[15px] font-semibold">{{ error }}</p>
      <RouterLink to="/" class="btn mt-4">返回概览</RouterLink>
    </div>

    <template v-else>
      <section class="card p-5 sm:p-6">
        <div class="flex flex-wrap items-start justify-between gap-4">
          <div class="min-w-0">
            <div class="flex items-center gap-2">
              <RouterLink to="/" class="text-[12px] text-ink-mute hover:text-brand">← 概览</RouterLink>
              <span class="text-[12px] text-ink-mute">/</span>
              <span class="font-mono text-[12px] uppercase tracking-wide text-ink-mute">{{ code }}</span>
            </div>
            <h1 class="mt-1.5 text-[22px] font-semibold tracking-tight">
              {{ entry?.name ?? indexData?.name ?? code }}
            </h1>
            <div class="mt-2 flex flex-wrap items-end gap-3">
              <span class="num text-[28px] font-semibold leading-none">{{ fmtPrice(close) }}</span>
              <span class="num mb-0.5 text-[12.5px] font-semibold" :class="toneClass(dayChange)">
                {{ fmtPctSigned(dayChange) }}
                <span class="ml-1 font-normal text-ink-mute">当日</span>
              </span>
              <span class="num mb-0.5 text-[12.5px]" :class="toneClass(ytd)">
                {{ fmtPctSigned(ytd) }}
                <span class="ml-1 text-ink-mute">YTD</span>
              </span>
            </div>
            <p class="mt-2 text-[12px] text-ink-mute">
              行情截至 {{ fmtDate(asOf) }} · {{ fmtInt(indexData?.events.length ?? 0) }} 次已解析调整
            </p>
          </div>

          <div class="flex flex-col items-end gap-2">
            <div class="flex rounded-full border border-line bg-canvas p-0.5 text-[12.5px] font-medium">
              <button
                v-if="entry?.hasWeights"
                type="button"
                class="rounded-full px-3.5 py-1.5 transition-colors"
                :class="tab === 'counterfactual' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft hover:text-brand'"
                @click="tab = 'counterfactual'"
              >
                冻结指数成份
              </button>
              <button
                type="button"
                class="rounded-full px-3.5 py-1.5 transition-colors"
                :class="tab === 'events' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft hover:text-brand'"
                @click="tab = 'events'"
              >
                调整事件
              </button>
              <button
                type="button"
                class="rounded-full px-3.5 py-1.5 transition-colors"
                :class="tab === 'funds' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft hover:text-brand'"
                @click="tab = 'funds'"
              >
                挂钩基金
              </button>
            </div>
            <span v-if="!entry?.hasWeights" class="text-[11px] text-ink-mute">
              {{ entry?.eventCount ? '该指数无完整官方权重，仅提供成分表现' : '该指数暂无已解析调整，仅展示行情' }}
            </span>
          </div>
        </div>
      </section>

      <WarningBar v-if="manifest?.warnings?.length" :warnings="manifest.warnings" />
      <div
        v-if="tab !== 'funds' && eventWarnings.length"
        class="rounded-card border border-warn/30 bg-warn/[0.07] px-4 py-3 text-[12.5px] leading-relaxed text-[#8a5a05]"
      >
        <p v-for="message in eventWarnings" :key="message">· {{ message }}</p>
      </div>

      <div
        :class="
          tab === 'funds' ? '' : 'grid gap-4 lg:grid-cols-[304px_minmax(0,1fr)] lg:items-start'
        "
      >
        <aside v-if="tab !== 'funds'" class="card flex flex-col overflow-hidden lg:sticky lg:top-[4.5rem]">
          <div class="flex items-center justify-between gap-2 border-b border-line px-4 py-3">
            <h2 class="text-[13.5px] font-semibold">调整事件</h2>
            <span class="text-[11px] text-ink-mute">{{ eventList.length }} 次</span>
          </div>
          <div class="max-h-[55vh] overflow-y-auto scroll-thin lg:max-h-[calc(100vh-12rem)]">
            <div v-if="!eventList.length" class="px-4 py-8 text-center text-[12px] text-ink-mute">
              该指数暂无已解析的调整事件。
            </div>
            <article
              v-for="event in eventList"
              :key="event.id"
              class="border-b border-line/60 last:border-0"
            >
              <button
                type="button"
                class="flex w-full items-start gap-2 px-3.5 py-3 text-left transition-colors"
                :class="event.id === selectedEvent?.id ? 'bg-brand/[0.045]' : 'hover:bg-canvas/70'"
                :aria-expanded="expandedId === event.id"
                @click="toggleEvent(event)"
              >
                <span class="min-w-0 flex-1">
                  <span class="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span
                      class="num text-[13px] font-semibold"
                      :class="event.id === selectedEvent?.id ? 'text-brand' : 'text-ink'"
                    >
                      {{ fmtDate(event.effectiveDate) }}
                    </span>
                    <span
                      class="rounded-full px-1.5 py-0.5 text-[10.5px] font-medium"
                      :class="eventKindClass(event)"
                    >
                      {{ eventKindLabel(event) }}
                    </span>
                  </span>
                  <span class="mt-1 flex flex-wrap items-center gap-x-2 text-[11px] text-ink-mute">
                    <span v-if="event.added.length" class="font-medium text-up">
                      +{{ event.added.length }}
                    </span>
                    <span v-if="event.removed.length" class="font-medium text-down">
                      −{{ event.removed.length }}
                    </span>
                    <span v-if="!event.added.length && !event.removed.length">无成分变动</span>
                    <span v-if="event.effectiveDate > asOf" class="text-brand">未生效</span>
                  </span>
                </span>
                <svg
                  class="mt-0.5 shrink-0 text-ink-mute transition-transform duration-200"
                  :class="expandedId === event.id ? 'rotate-180' : ''"
                  width="13"
                  height="13"
                  viewBox="0 0 16 16"
                  fill="none"
                  aria-hidden="true"
                >
                  <path
                    d="M4 6.5 8 10.5 12 6.5"
                    stroke="currentColor"
                    stroke-width="1.6"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  />
                </svg>
              </button>

              <div v-if="expandedId === event.id" class="space-y-2.5 border-t border-line/50 bg-canvas/40 px-3.5 py-3">
                <div class="flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-ink-mute">
                  <span>公告 {{ fmtDate(event.announceDate) }}</span>
                  <span>计算 {{ fmtDate(event.calcDate) }}</span>
                  <span class="font-medium text-ink-soft">生效 {{ fmtDate(event.effectiveDate) }}</span>
                </div>

                <div v-if="event.added.length">
                  <p class="text-[11px] font-medium text-up">调入 {{ event.added.length }}</p>
                  <ul class="mt-1 space-y-0.5">
                    <li
                      v-for="member in event.added"
                      :key="member.code"
                      class="flex items-baseline gap-2 text-[11.5px]"
                    >
                      <span class="truncate text-ink-soft">{{ member.name || member.code }}</span>
                      <span class="shrink-0 font-mono text-[10.5px] text-ink-mute">
                        {{ member.code }}
                      </span>
                    </li>
                  </ul>
                </div>

                <div v-if="event.removed.length">
                  <p class="text-[11px] font-medium text-down">调出 {{ event.removed.length }}</p>
                  <ul class="mt-1 space-y-0.5">
                    <li
                      v-for="member in event.removed"
                      :key="member.code"
                      class="flex items-baseline gap-2 text-[11.5px]"
                    >
                      <span class="truncate text-ink-soft">{{ member.name || member.code }}</span>
                      <span class="shrink-0 font-mono text-[10.5px] text-ink-mute">
                        {{ member.code }}
                      </span>
                    </li>
                  </ul>
                </div>

                <p
                  v-if="event.weightOnly && !event.added.length && !event.removed.length"
                  class="text-[11.5px] leading-relaxed text-ink-mute"
                >
                  本次检讨未改动成分，仅重估权重。
                </p>

                <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px]">
                  <a
                    :href="event.source"
                    target="_blank"
                    rel="noreferrer"
                    class="text-brand underline decoration-dotted underline-offset-2"
                  >
                    {{ eventSourceLabel(event) }}
                  </a>
                  <span v-if="event.effectiveInferred" class="text-[#8a5a05]">生效日由公告日推导</span>
                </div>
              </div>
            </article>
          </div>
        </aside>

        <div class="min-w-0 space-y-5">
          <section
            v-if="selectedEvent && tab !== 'funds' && !loading && !stocksLoading"
            class="card flex flex-wrap items-center justify-between gap-x-5 gap-y-2 px-4 py-3 sm:px-5"
          >
            <div class="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-[12px]">
              <span class="font-semibold">生效 {{ fmtDate(selectedEvent.effectiveDate) }}</span>
              <span v-if="selectedEvent.announceDate" class="text-ink-mute">
                公告 {{ fmtDate(selectedEvent.announceDate) }}
              </span>
              <span v-if="selectedEvent.calcDate" class="text-ink-mute">
                计算 {{ fmtDate(selectedEvent.calcDate) }}
              </span>
              <span
                v-if="selectedEvent.added.length"
                class="rounded-full bg-up/10 px-2 py-0.5 text-[11px] font-medium text-up"
              >
                调入 {{ selectedEvent.added.length }}
              </span>
              <span
                v-if="selectedEvent.removed.length"
                class="rounded-full bg-down/10 px-2 py-0.5 text-[11px] font-medium text-down"
              >
                调出 {{ selectedEvent.removed.length }}
              </span>
              <span v-if="selectedEvent.weightOnly" class="rounded-full bg-canvas px-2 py-0.5 text-[11px] text-ink-soft">
                仅权重重估
              </span>
              <span
                v-if="selectedEvent.effectiveInferred"
                class="rounded-full bg-warn/10 px-2 py-0.5 text-[11px] text-[#8a5a05]"
              >
                生效日推导
              </span>
              <span
                v-if="selectedEvent.effectiveDate > asOf"
                class="rounded-full bg-brand-soft px-2 py-0.5 text-[11px] text-brand"
              >
                尚未生效
              </span>
            </div>
            <a
              :href="selectedEvent.source"
              target="_blank"
              rel="noreferrer"
              class="shrink-0 text-[11.5px] text-brand underline decoration-dotted underline-offset-2"
            >
              {{ eventSourceLabel(selectedEvent) }}
            </a>
          </section>

          <div
            v-if="loading || (stocksLoading && tab !== 'funds')"
            class="card grid h-64 place-items-center text-[13px] text-ink-mute"
          >
            正在解码行情面板…
          </div>

          <template v-else-if="tab === 'funds'">
            <MetricGrid v-if="!fundsLoading && indexFunds.length" :items="fundMetrics" :columns="4" />

            <section class="card p-4 sm:p-5">
              <div class="mb-3 flex flex-wrap items-end justify-between gap-3">
                <div class="min-w-0">
                  <h2 class="text-[15px] font-semibold">
                    挂钩 {{ entry?.name ?? code }} 的基金
                  </h2>
                  <p class="mt-0.5 text-[12px] leading-relaxed text-ink-mute">
                    港股 ETF 来自 etnet，内地基金按基金概况里的“跟踪标的”归类；规模为最新报告期净资产。
                    港股同一产品的多柜台已合并，括号内为柜台数。
                  </p>
                </div>
                <div class="flex rounded-full border border-line bg-canvas p-0.5 text-[12px]">
                  <button
                    type="button"
                    class="rounded-full px-3 py-1 transition-colors"
                    :class="fundFilter === 'all' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                    @click="fundFilter = 'all'"
                  >
                    全部 {{ fundSummary.total }}
                  </button>
                  <button
                    type="button"
                    class="rounded-full px-3 py-1 transition-colors"
                    :class="fundFilter === 'hk' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                    @click="fundFilter = 'hk'"
                  >
                    港股 {{ fundSummary.hk }}
                  </button>
                  <button
                    type="button"
                    class="rounded-full px-3 py-1 transition-colors"
                    :class="fundFilter === 'etf' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                    @click="fundFilter = 'etf'"
                  >
                    内地场内 {{ fundSummary.onshore }}
                  </button>
                  <button
                    type="button"
                    class="rounded-full px-3 py-1 transition-colors"
                    :class="fundFilter === 'of' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                    @click="fundFilter = 'of'"
                  >
                    场外 {{ fundSummary.offExchange }}
                  </button>
                </div>
              </div>

              <div
                v-if="fundsLoading"
                class="grid h-40 place-items-center text-[13px] text-ink-mute"
              >
                正在读取基金清单…
              </div>
              <div
                v-else-if="fundsError"
                class="rounded-card border border-up/30 bg-up/[0.05] px-4 py-4 text-[12.5px] text-up"
              >
                {{ fundsError }}
              </div>
              <div
                v-else-if="!fundRows.length"
                class="grid h-40 place-items-center text-center text-[13px] text-ink-mute"
              >
                <div>
                  <p>暂无收录。</p>
                  <p v-if="!indexFunds.length" class="mt-1 text-[12px]">
                    先运行 <code class="rounded bg-canvas px-1 py-0.5 font-mono">ict update</code>
                    抓取挂钩基金清单。
                  </p>
                </div>
              </div>
              <div v-else class="overflow-x-auto scroll-thin">
                <table class="w-full min-w-[760px] border-collapse">
                  <thead>
                    <tr class="border-b border-line">
                      <th class="table-head pl-1">代码</th>
                      <th class="table-head">名称</th>
                      <th class="table-head">类型</th>
                      <th class="table-head">市场</th>
                      <th class="table-head text-right">规模（亿元）</th>
                      <th class="table-head text-right">成立</th>
                      <th class="table-head">管理人</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr
                      v-for="fund in fundRows"
                      :key="fund.code"
                      class="border-b border-line/60 last:border-0"
                    >
                      <td class="table-cell pl-1">
                        <a
                          :href="fundLink(fund)"
                          target="_blank"
                          rel="noreferrer"
                          class="font-mono text-[11.5px] text-brand underline decoration-dotted underline-offset-2"
                        >
                          {{ fund.code }}
                        </a>
                      </td>
                      <td class="table-cell">
                        <span class="font-medium text-ink">{{ fund.name }}</span>
                        <span v-if="fund.counters && fund.counters > 1" class="ml-2 text-[11px] text-ink-mute">
                          {{ fund.counters }} 个柜台
                        </span>
                      </td>
                      <td class="table-cell text-ink-soft">{{ fund.kind }}</td>
                      <td class="table-cell text-ink-soft">{{ fundMarketLabel(fund) }}</td>
                      <td class="table-cell num text-right">
                        {{ fund.size ? fmtPrice(fund.size) : '—' }}
                      </td>
                      <td class="table-cell num text-right text-ink-soft">
                        {{ fund.since ? fmtDate(fund.since) : '—' }}
                      </td>
                      <td class="table-cell text-ink-soft">{{ fund.company || '—' }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>

              <p v-if="indexFunds.length" class="mt-3 text-[11px] text-ink-mute">
                共 {{ fundSummary.total }} 只；规模为各份额最新报告期净资产，港股 ETF 不提供规模。
              </p>
            </section>
          </template>

          <div
            v-else-if="!selectedEvent && tab !== 'events'"
            class="card grid h-48 place-items-center text-[13px] text-ink-mute"
          >
            该指数暂无已解析的调整事件。
          </div>

          <template v-else-if="tab === 'counterfactual'">
            <template v-if="counterfactual">
              <MetricGrid v-if="counterfactual.metrics" :items="counterfactualMetrics" :columns="3" />

              <section class="card p-4 sm:p-5">
                <div class="mb-3 flex flex-wrap items-end justify-between gap-2">
                  <div>
                    <h2 class="text-[15px] font-semibold">冻结事件前权重的指数走势</h2>
                    <p class="mt-0.5 text-[12px] text-ink-mute">
                      从 {{ fmtDate(counterfactual.baseDate) }} 收盘起，组合与指数均归一化为 100；组合权重只随价格漂移。
                    </p>
                  </div>
                  <span class="rounded-full bg-brand-soft px-2.5 py-1 text-[11.5px] font-medium text-brand">
                    {{ counterfactual.days }} 个交易日
                  </span>
                </div>
                <ChartPanel
                  :option="counterfactualOption"
                  :height="380"
                  :empty="counterfactual.dates.length < 2"
                  empty-text="生效日尚未到来，暂无调整后的行情可比。"
                />
              </section>

              <section class="card p-4 sm:p-5">
                <div class="mb-3 flex items-center justify-between">
                  <h2 class="text-[15px] font-semibold">冻结组合持仓</h2>
                  <span class="text-[11.5px] text-ink-mute">
                    {{ counterfactual.holdings.length }} 只 · 起始权重已从计算日漂移到 B
                  </span>
                </div>
                <div class="max-h-80 overflow-auto scroll-thin">
                  <table class="w-full min-w-[560px] border-collapse">
                    <thead class="sticky top-0 z-10 bg-surface">
                      <tr class="border-b border-line">
                        <th class="table-head pl-1">成分</th>
                        <th class="table-head text-right">起始权重</th>
                        <th class="table-head text-right">期末权重</th>
                        <th class="table-head text-right">状态</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr
                        v-for="holding in [...counterfactual.holdings].sort((a, b) => b.endWeight - a.endWeight)"
                        :key="holding.code"
                        class="border-b border-line/60 last:border-0"
                      >
                        <td class="table-cell pl-1">
                          <span class="font-medium text-ink">{{ holding.name || holding.code }}</span>
                          <span class="ml-2 font-mono text-[11px] text-ink-mute">{{ holding.code }}</span>
                        </td>
                        <td class="table-cell num text-right">{{ fmtWeight(holding.startWeight * 100) }}</td>
                        <td class="table-cell num text-right">{{ fmtWeight(holding.endWeight * 100) }}</td>
                        <td class="table-cell text-right">
                          <span v-if="holding.dead" class="rounded-full bg-canvas px-2 py-0.5 text-[11px] text-ink-mute">
                            行情中止
                          </span>
                          <span v-else class="text-[11px] text-ink-mute">正常</span>
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </div>
              </section>
            </template>
            <div v-else class="card grid h-48 place-items-center text-[13px] text-ink-mute">
              该事件缺少完整的 Before 权重，无法冻结指数成份。
            </div>
          </template>

          <template v-else-if="performance">
            <section class="card flex flex-wrap items-center gap-3 px-4 py-3 sm:px-5">
              <div class="flex flex-wrap items-center gap-4">
                <div class="flex items-center gap-1.5">
                  <span class="text-[11px] text-ink-mute">收益口径</span>
                  <div class="flex rounded-full border border-line bg-canvas p-0.5 text-[12px]">
                    <button
                      type="button"
                      class="rounded-full px-3 py-1 transition-colors"
                      :class="field === 'price' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                      @click="field = 'price'"
                    >
                      价格
                    </button>
                    <button
                      type="button"
                      class="rounded-full px-3 py-1 transition-colors"
                      :class="field === 'total' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                      @click="field = 'total'"
                    >
                      含股息
                    </button>
                  </div>
                </div>
                <div
                  v-if="performance.added.weightedCurve || performance.removed.weightedCurve"
                  class="flex items-center gap-1.5"
                >
                  <span class="text-[11px] text-ink-mute">组合</span>
                  <div class="flex rounded-full border border-line bg-canvas p-0.5 text-[12px]">
                    <button
                      type="button"
                      class="rounded-full px-3 py-1 transition-colors"
                      :class="weighting === 'equal' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                      @click="weighting = 'equal'"
                    >
                      等权
                    </button>
                    <button
                      type="button"
                      class="rounded-full px-3 py-1 transition-colors"
                      :class="weighting === 'weighted' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                      @click="weighting = 'weighted'"
                    >
                      按官方权重
                    </button>
                  </div>
                </div>
              </div>
            </section>

            <section class="card p-4 sm:p-5">
              <div class="mb-3 flex flex-wrap items-end justify-between gap-3">
                <div class="min-w-0">
                  <h2 class="text-[15px] font-semibold">
                    {{ chartMode === 'group' ? '调入 / 调出组合与指数' : '成分走势' }}
                  </h2>
                  <p class="mt-0.5 text-[12px] text-ink-mute">
                    <template v-if="chartMode === 'group'">
                      以 {{ fmtDate(performance.baseDate) }} 收盘为 100；{{ weighting === 'weighted' ? '组内按官方权重' : '组内等权' }}，买入后不再平衡。
                    </template>
                    <template v-else>
                      调入与调出成分都从 {{ fmtDate(performance.baseDate) }} 收盘归一化为 100；调入为实线、调出为虚线，指数为深色虚线。
                    </template>
                  </p>
                </div>
                <div class="flex flex-wrap items-center gap-2">
                  <div class="flex rounded-full border border-line bg-canvas p-0.5 text-[12px]">
                    <button
                      type="button"
                      class="rounded-full px-3 py-1 transition-colors"
                      :class="chartMode === 'group' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                      @click="chartMode = 'group'"
                    >
                      组合
                    </button>
                    <button
                      type="button"
                      class="rounded-full px-3 py-1 transition-colors"
                      :class="chartMode === 'members' ? 'bg-white text-brand shadow-sm' : 'text-ink-soft'"
                      @click="chartMode = 'members'"
                    >
                      成分
                    </button>
                  </div>
                  <div
                    v-if="chartMode === 'group'"
                    class="flex items-center gap-1.5 text-[11.5px] text-ink-mute"
                  >
                    <span>指数至今</span>
                    <span class="num font-semibold" :class="toneClass(performance.indexSince)">
                      {{ fmtPctSigned(performance.indexSince) }}
                    </span>
                  </div>
                </div>
              </div>
              <ChartPanel
                :option="chartMode === 'group' ? groupCurveOption : memberCurveOption"
                :height="360"
                :empty="chartMode === 'group' ? performance.dates.length < 2 : memberRows.length === 0"
                :empty-text="chartMode === 'group' ? '生效日尚未到来，暂无调整后的行情可比。' : '该事件没有可比成分。'"
              />
            </section>

            <section class="card p-4 sm:p-5">
              <div class="mb-3 flex items-center justify-between">
                <h2 class="text-[15px] font-semibold">各期限收益对比</h2>
                <span class="text-[11.5px] text-ink-mute">相对 B 日收盘</span>
              </div>
              <div class="overflow-x-auto scroll-thin">
                <table class="w-full min-w-[560px] border-collapse">
                  <thead>
                    <tr class="border-b border-line">
                      <th class="table-head pl-1">组合</th>
                      <th v-for="horizon in HORIZONS" :key="horizon.label" class="table-head text-right">
                        {{ horizon.label }}
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr
                      v-for="row in horizonRows"
                      :key="row.label"
                      class="border-b border-line/60 last:border-0"
                      :class="row.label === '指数' ? 'bg-canvas/50' : ''"
                    >
                      <td class="table-cell pl-1" :class="row.strong ? 'font-semibold text-ink' : ''">
                        {{ row.label }}
                      </td>
                      <td
                        v-for="horizon in HORIZONS"
                        :key="horizon.label"
                        class="table-cell num text-right"
                        :class="toneClass(row.values[horizon.label])"
                      >
                        {{ fmtPctSigned(row.values[horizon.label]) }}
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </section>

            <section class="card p-4 sm:p-5">
              <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-center gap-2">
                  <h2 class="text-[15px] font-semibold">{{ groupLabel }} · 成分明细</h2>
                  <span class="text-[11.5px] text-ink-mute">
                    {{ field === 'price' ? '价格口径（不含股息）' : '后复权口径（含股息）' }}
                  </span>
                </div>
                <div class="flex rounded-full border border-line bg-canvas p-0.5 text-[12px]">
                  <button
                    type="button"
                    class="rounded-full px-3 py-1 transition-colors disabled:opacity-40"
                    :class="effectiveMemberSide === 'added' ? 'bg-white text-up shadow-sm' : 'text-ink-soft'"
                    :disabled="performance.added.members.length === 0"
                    @click="memberSide = 'added'"
                  >
                    调入 {{ performance.added.members.length }}
                  </button>
                  <button
                    type="button"
                    class="rounded-full px-3 py-1 transition-colors disabled:opacity-40"
                    :class="effectiveMemberSide === 'removed' ? 'bg-white text-down shadow-sm' : 'text-ink-soft'"
                    :disabled="performance.removed.members.length === 0"
                    @click="memberSide = 'removed'"
                  >
                    调出 {{ performance.removed.members.length }}
                  </button>
                </div>
              </div>
              <PerformanceTable
                :rows="activeGroupRows"
                :show-weight="effectiveMemberSide === 'added' ? !!selectedEvent?.after : !!selectedEvent?.before"
              />
            </section>
          </template>
        </div>
      </div>
    </template>
  </div>
</template>
