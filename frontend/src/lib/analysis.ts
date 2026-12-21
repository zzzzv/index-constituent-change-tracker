/** 冻结指数成份的走势模拟与事件成分表现（纯函数，输入解码后的数据集）。 */

import type { Event, Member, Snapshot, StocksData } from '@/data/decode'
import {
  annualize,
  annualizedVol,
  cumulativeReturns,
  findStock,
  indexAtOrBefore,
  indexValue,
  lastIndexBefore,
  maxDrawdown,
  stockName,
  stockValue,
} from '@/lib/series'
import type { StockSeries } from '@/data/decode'

export interface SimHolding {
  code: string
  name: string
  startWeight: number
  endWeight: number
  dead: boolean
  lastReal: number
}

export interface CounterfactualMetrics {
  simulationReturn: number
  benchmarkReturn: number
  excess: number
  annualizedSimulation: number | null
  annualizedBenchmark: number | null
  annualizedExcess: number | null
  trackingError: number | null
  maxDrawdownSimulation: number
  maxDrawdownBenchmark: number
}

export interface CounterfactualResult {
  baseIndex: number
  baseDate: number
  dates: number[]
  simulated: number[]
  benchmark: number[]
  holdings: SimHolding[]
  missing: string[]
  days: number
  metrics: CounterfactualMetrics | null
}

interface DriftingHolding {
  code: string
  name: string
  weight: number
  stock: StockSeries
  lastReal: number
}

/**
 * 冻结 event 的 Before 权重：先用价格收益从计算日漂移到生效日前一交易日 B，
 * 再归一化；B 之后不再平衡，只随价格漂移。
 */
export function simulateCounterfactual(
  event: Event,
  calendar: number[],
  indexClose: Float32Array,
  indexStart: number,
  stocks: StocksData,
): CounterfactualResult | null {
  const rawWeights = event.before?.weights ?? {}
  if (Object.keys(rawWeights).length === 0) return null

  const baseIndex = lastIndexBefore(calendar, event.effectiveDate)
  if (baseIndex < 0) return null
  const indexAtBase = indexValue(indexClose, indexStart, baseIndex)
  if (!indexAtBase) return null

  const calcIndex = Math.max(indexAtOrBefore(calendar, event.calcDate), 0)
  const holdings: DriftingHolding[] = []
  const missing: string[] = []

  for (const [code, weight] of Object.entries(rawWeights)) {
    if (!(weight > 0)) continue
    const stock = findStock(stocks, code)
    if (!stock) {
      missing.push(code)
      continue
    }
    const priceCalc = stockValue(stock, calcIndex, 'price')
    const priceBase = stockValue(stock, baseIndex, 'price')
    if (!priceCalc || !priceBase) {
      missing.push(code)
      continue
    }
    holdings.push({
      code,
      name: stockName(stocks, code),
      weight: (weight * priceBase) / priceCalc,
      stock,
      lastReal: stock.lastReal,
    })
  }
  if (holdings.length === 0) return null

  const totalWeight = holdings.reduce((sum, h) => sum + h.weight, 0)
  for (const h of holdings) h.weight /= totalWeight

  const current = holdings.map((h) => ({ ...h }))
  const simulated = new Array<number>(calendar.length - baseIndex).fill(100)
  const benchmark = new Array<number>(calendar.length - baseIndex).fill(100)
  let level = 100

  for (let i = baseIndex + 1; i < calendar.length; i++) {
    let portfolioReturn = 0
    for (const h of current) {
      const prev = stockValue(h.stock, i - 1, 'price')
      const now = stockValue(h.stock, i, 'price')
      const r = prev && now ? now / prev - 1 : 0
      portfolioReturn += h.weight * r
      if (prev && now) h.weight *= 1 + r
    }
    const growth = 1 + portfolioReturn
    for (const h of current) h.weight /= growth
    level *= growth
    simulated[i - baseIndex] = level

    const close = indexValue(indexClose, indexStart, i)
    benchmark[i - baseIndex] = close ? (100 * close) / indexAtBase : benchmark[i - baseIndex - 1]
  }

  const offsets = Array.from({ length: simulated.length }, (_, i) => baseIndex + i)
  const dates = offsets.map((i) => calendar[i])
  const days = simulated.length - 1

  let metrics: CounterfactualMetrics | null = null
  if (days > 0) {
    const simulationReturn = simulated[simulated.length - 1] / 100 - 1
    const benchmarkReturn = benchmark[benchmark.length - 1] / 100 - 1
    const simReturns = cumulativeReturns(simulated)
    const benchReturns = cumulativeReturns(benchmark)
    const diff = simReturns.map((value, i) => value - benchReturns[i])
    const annualizedSimulation = annualize(simulationReturn, days)
    const annualizedBenchmark = annualize(benchmarkReturn, days)
    metrics = {
      simulationReturn,
      benchmarkReturn,
      excess: simulationReturn - benchmarkReturn,
      annualizedSimulation,
      annualizedBenchmark,
      annualizedExcess:
        annualizedSimulation !== null && annualizedBenchmark !== null
          ? annualizedSimulation - annualizedBenchmark
          : null,
      trackingError: annualizedVol(diff),
      maxDrawdownSimulation: maxDrawdown(simulated),
      maxDrawdownBenchmark: maxDrawdown(benchmark),
    }
  }

  return {
    baseIndex,
    baseDate: calendar[baseIndex],
    dates,
    simulated,
    benchmark,
    holdings: current.map((h) => ({
      code: h.code,
      name: h.name,
      startWeight: holdings.find((item) => item.code === h.code)?.weight ?? h.weight,
      endWeight: h.weight,
      dead: isStale(h.lastReal, calendar.length),
      lastReal: h.lastReal,
    })),
    missing,
    days,
    metrics,
  }
}

/** 最后一个真实成交日落后超过这么多个交易日，才视为行情中止（长期停牌/退市）；短期停牌或抓取滞后不算。 */
export const STALE_TRADING_DAYS = 5

function isStale(lastReal: number, calendarLength: number): boolean {
  return lastReal < calendarLength - 1 - STALE_TRADING_DAYS
}

export const HORIZONS: { label: string; days: number | null }[] = [
  { label: '1 周', days: 5 },
  { label: '1 月', days: 21 },
  { label: '3 月', days: 63 },
  { label: '6 月', days: 126 },
  { label: '1 年', days: 252 },
  { label: '至今', days: null },
]

export type HorizonReturns = Record<string, number | null>

export interface MemberPerformance {
  code: string
  name: string
  officialWeight: number | null
  curve: number[]
  horizons: HorizonReturns
  sinceReturn: number
  excessSince: number | null
  maxDrawdown: number
  dead: boolean
  lastReal: number
}

export interface GroupPerformance {
  members: MemberPerformance[]
  equalCurve: number[]
  weightedCurve: number[] | null
  equalHorizons: HorizonReturns
  weightedHorizons: HorizonReturns | null
  equalSince: number | null
  weightedSince: number | null
}

export interface EventPerformanceResult {
  baseIndex: number
  baseDate: number
  dates: number[]
  indexCurve: number[]
  indexHorizons: HorizonReturns
  indexSince: number | null
  added: GroupPerformance
  removed: GroupPerformance
  hasWeights: boolean
  missing: string[]
}

function horizonReturns(curve: number[], lastIndex: number): HorizonReturns {
  const out: HorizonReturns = {}
  for (const horizon of HORIZONS) {
    const pos = horizon.days === null ? lastIndex : horizon.days
    if (pos >= 0 && pos <= lastIndex && pos < curve.length) {
      out[horizon.label] = curve[pos] / 100 - 1
    } else {
      out[horizon.label] = null
    }
  }
  return out
}

function buildGroup(
  members: Member[],
  snapshot: Snapshot | undefined,
  field: 'price' | 'total',
  baseIndex: number,
  calendar: number[],
  stocks: StocksData,
  missing: string[],
): GroupPerformance {
  const seen = new Set<string>()
  const rows: MemberPerformance[] = []
  const length = calendar.length - baseIndex

  for (const member of members) {
    if (seen.has(member.code)) continue
    seen.add(member.code)
    const stock = findStock(stocks, member.code)
    const base = stock ? stockValue(stock, baseIndex, field) : null
    if (!stock || !base) {
      missing.push(member.code)
      continue
    }
    const curve: number[] = []
    let last = base
    for (let i = baseIndex; i < calendar.length; i++) {
      const value = stockValue(stock, i, field)
      if (value) last = value
      curve.push((100 * last) / base)
    }
    rows.push({
      code: member.code,
      name: member.name || stockName(stocks, member.code),
      officialWeight: snapshot?.weights?.[member.code] ?? null,
      curve,
      horizons: horizonReturns(curve, length - 1),
      sinceReturn: curve[curve.length - 1] / 100 - 1,
      excessSince: null,
      maxDrawdown: maxDrawdown(curve),
      dead: isStale(stock.lastReal, calendar.length),
      lastReal: stock.lastReal,
    })
  }

  const equalCurve = combineCurves(rows, null)
  const weights = rows.map((row) => row.officialWeight)
  const hasWeights = weights.every((w): w is number => w !== null && w > 0)
  const weightedCurve = hasWeights
    ? combineCurves(rows, weights as number[])
    : null

  return {
    members: rows,
    equalCurve,
    weightedCurve,
    equalHorizons: horizonReturns(equalCurve, length - 1),
    weightedHorizons: weightedCurve ? horizonReturns(weightedCurve, length - 1) : null,
    equalSince: equalCurve.length ? equalCurve[equalCurve.length - 1] / 100 - 1 : null,
    weightedSince: weightedCurve ? weightedCurve[weightedCurve.length - 1] / 100 - 1 : null,
  }
}

function combineCurves(rows: MemberPerformance[], weights: number[] | null): number[] {
  if (rows.length === 0) return []
  const length = rows[0].curve.length
  const out = new Array<number>(length).fill(0)
  if (weights) {
    const total = weights.reduce((sum, w) => sum + w, 0)
    rows.forEach((row, idx) => {
      const weight = total > 0 ? weights[idx] / total : 1 / rows.length
      for (let i = 0; i < length; i++) out[i] += weight * row.curve[i]
    })
  } else {
    for (let i = 0; i < length; i++) {
      out[i] = rows.reduce((sum, row) => sum + row.curve[i], 0) / rows.length
    }
  }
  return out
}

const EMPTY_GROUP: GroupPerformance = {
  members: [],
  equalCurve: [],
  weightedCurve: null,
  equalHorizons: {},
  weightedHorizons: null,
  equalSince: null,
  weightedSince: null,
}

export function analyzeEventPerformance(
  event: Event,
  calendar: number[],
  indexClose: Float32Array,
  indexStart: number,
  stocks: StocksData,
  field: 'price' | 'total' = 'price',
): EventPerformanceResult | null {
  const baseIndex = lastIndexBefore(calendar, event.effectiveDate)
  if (baseIndex < 0) return null
  const indexAtBase = indexValue(indexClose, indexStart, baseIndex)
  if (!indexAtBase) return null

  const missing: string[] = []
  const indexCurve: number[] = []
  for (let i = baseIndex; i < calendar.length; i++) {
    const close = indexValue(indexClose, indexStart, i)
    indexCurve.push(close ? (100 * close) / indexAtBase : indexCurve[indexCurve.length - 1] ?? 100)
  }

  const added = event.added?.length
    ? buildGroup(event.added, event.after, field, baseIndex, calendar, stocks, missing)
    : EMPTY_GROUP
  const removed = event.removed?.length
    ? buildGroup(event.removed, event.before, field, baseIndex, calendar, stocks, missing)
    : EMPTY_GROUP

  const indexSince = indexCurve[indexCurve.length - 1] / 100 - 1
  for (const group of [added, removed]) {
    for (const member of group.members) {
      member.excessSince = member.sinceReturn - indexSince
    }
  }

  return {
    baseIndex,
    baseDate: calendar[baseIndex],
    dates: calendar.slice(baseIndex),
    indexCurve,
    indexHorizons: horizonReturns(indexCurve, indexCurve.length - 1),
    indexSince,
    added,
    removed,
    hasWeights: Boolean(event.before?.weights && event.after?.weights),
    missing,
  }
}
