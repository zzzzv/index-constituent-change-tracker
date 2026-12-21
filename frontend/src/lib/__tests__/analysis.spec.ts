import { describe, expect, it } from 'vitest'

import type { Event, StocksData } from '@/data/decode'
import { analyzeEventPerformance, simulateCounterfactual } from '@/lib/analysis'
import { lastIndexBefore, maxDrawdown } from '@/lib/series'

const calendar = [20260101, 20260102, 20260103, 20260104, 20260105, 20260106]
const indexClose = new Float32Array([100, 100, 100, 150, 150, 150])
const indexStart = 0

const stocks: StocksData = {
  v: 1,
  codes: ['00001', '00002'],
  names: ['A', 'B'],
  series: [
    { start: 0, lastReal: 5, price: new Float32Array([10, 10, 10, 20, 20, 20]), total: new Float32Array([10, 10, 10, 20, 20, 20]) },
    { start: 0, lastReal: 5, price: new Float32Array([10, 10, 10, 10, 10, 10]), total: new Float32Array([10, 10, 10, 10, 10, 10]) },
  ],
}

function quarterlyEvent(overrides: Partial<Event> = {}): Event {
  return {
    id: 'TEST-20260104',
    indexCode: 'TEST',
    kind: 'quarterly',
    announceDate: 20251220,
    calcDate: 20260101,
    effectiveDate: 20260104,
    added: [{ code: '00001', name: 'A', weight: 50 }],
    removed: [{ code: '00002', name: 'B', weight: 50 }],
    before: { asOf: 20260101, weights: { '00001': 50, '00002': 50 } },
    after: { asOf: 20260101, weights: { '00001': 50, '00002': 50 } },
    source: '',
    ...overrides,
  }
}

describe('simulateCounterfactual', () => {
  it('drifts Before weights to B and then holds them without rebalancing', () => {
    const result = simulateCounterfactual(quarterlyEvent(), calendar, indexClose, indexStart, stocks)
    expect(result).not.toBeNull()
    expect(result!.baseDate).toBe(20260103)
    expect(result!.simulated).toEqual([100, 150, 150, 150])
    expect(result!.benchmark).toEqual([100, 150, 150, 150])
    expect(result!.metrics!.excess).toBeCloseTo(0, 10)

    const a = result!.holdings.find((holding) => holding.code === '00001')!
    const b = result!.holdings.find((holding) => holding.code === '00002')!
    expect(a.startWeight).toBeCloseTo(0.5, 10)
    expect(a.endWeight).toBeCloseTo(2 / 3, 10)
    expect(b.endWeight).toBeCloseTo(1 / 3, 10)
  })

  it('only marks members stale after more than five missing trading days', () => {
    const longCalendar = Array.from({ length: 12 }, (_, i) => 20260101 + i)
    const longIndex = new Float32Array(12).fill(100)
    const makeStocks = (lastReal: number): StocksData => ({
      ...stocks,
      series: [
        { start: 0, lastReal: 11, price: new Float32Array(12).fill(10), total: new Float32Array(12).fill(10) },
        { start: 0, lastReal, price: new Float32Array(12).fill(10), total: new Float32Array(12).fill(10) },
      ],
    })

    const recent = makeStocks(6) // 落后 5 个交易日：仍不算中止
    const recentSim = simulateCounterfactual(quarterlyEvent(), longCalendar, longIndex, 0, recent)!
    expect(recentSim.holdings.find((h) => h.code === '00002')!.dead).toBe(false)
    const recentPerf = analyzeEventPerformance(quarterlyEvent(), longCalendar, longIndex, 0, recent, 'price')!
    expect(recentPerf.removed.members[0].dead).toBe(false)

    const old = makeStocks(5) // 落后 6 个交易日：行情中止
    const oldSim = simulateCounterfactual(quarterlyEvent(), longCalendar, longIndex, 0, old)!
    expect(oldSim.holdings.find((h) => h.code === '00002')!.dead).toBe(true)
  })

  it('skips members without a price on the calculation day', () => {
    const late = {
      ...stocks,
      series: [
        stocks.series[0],
        { ...stocks.series[1], start: 2 },
      ],
    }
    const result = simulateCounterfactual(quarterlyEvent(), calendar, indexClose, indexStart, late)
    expect(result).not.toBeNull()
    expect(result!.missing).toContain('00002')
    expect(result!.holdings).toHaveLength(1)
    expect(result!.simulated).toEqual([100, 200, 200, 200])
  })
})

describe('analyzeEventPerformance', () => {
  it('normalizes members at B and computes excess versus the index', () => {
    const result = analyzeEventPerformance(
      quarterlyEvent(),
      calendar,
      indexClose,
      indexStart,
      stocks,
      'price',
    )!
    expect(result.baseDate).toBe(20260103)
    expect(result.indexCurve).toEqual([100, 150, 150, 150])
    expect(result.indexSince).toBeCloseTo(0.5, 10)

    expect(result.added.members).toHaveLength(1)
    expect(result.added.members[0].sinceReturn).toBeCloseTo(1, 10)
    expect(result.added.members[0].excessSince).toBeCloseTo(0.5, 10)
    expect(result.added.members[0].horizons['1 周']).toBeNull()
    expect(result.added.members[0].horizons['至今']).toBeCloseTo(1, 10)

    expect(result.removed.members[0].sinceReturn).toBeCloseTo(0, 10)
    expect(result.removed.equalSince).toBeCloseTo(0, 10)
  })
})

describe('series helpers', () => {
  it('finds the last index strictly before a date', () => {
    expect(lastIndexBefore(calendar, 20260104)).toBe(2)
    expect(lastIndexBefore(calendar, 20260101)).toBe(-1)
    expect(lastIndexBefore(calendar, 20260107)).toBe(5)
  })

  it('computes max drawdown', () => {
    expect(maxDrawdown([100, 120, 90, 110])).toBeCloseTo(0.25, 10)
    expect(maxDrawdown([100, 110, 120])).toBe(0)
  })
})
