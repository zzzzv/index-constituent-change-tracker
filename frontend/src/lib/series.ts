/** 交易日历与序列的纯函数工具。日期一律为 yyyymmdd 整数。 */

import type { StockSeries, StocksData } from '@/data/decode'

/** 找到最后一个 date < target 的日历下标；无则 -1。 */
export function lastIndexBefore(calendar: number[], target: number): number {
  let lo = 0
  let hi = calendar.length - 1
  let ans = -1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (calendar[mid] < target) {
      ans = mid
      lo = mid + 1
    } else {
      hi = mid - 1
    }
  }
  return ans
}

/** 找到最后一个 date <= target 的日历下标；无则 -1。 */
export function indexAtOrBefore(calendar: number[], target: number): number {
  let lo = 0
  let hi = calendar.length - 1
  let ans = -1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (calendar[mid] <= target) {
      ans = mid
      lo = mid + 1
    } else {
      hi = mid - 1
    }
  }
  return ans
}

/** 找到第一个 date >= target 的日历下标；无则 -1。 */
export function indexAtOrAfter(calendar: number[], target: number): number {
  const before = indexAtOrBefore(calendar, target)
  if (before >= 0 && calendar[before] === target) return before
  return before + 1 < calendar.length ? before + 1 : -1
}

/** 上一年最后一个交易日的下标（用于 YTD）。 */
export function lastIndexOfYearBefore(calendar: number[], year: number): number {
  return lastIndexBefore(calendar, year * 10000 + 101)
}

/** 取个股在某日历下标上的值；未来/未上市返回 null。 */
export function stockValue(
  stock: StockSeries | undefined,
  i: number,
  field: 'price' | 'total',
): number | null {
  if (!stock) return null
  const offset = i - stock.start
  const values = field === 'price' ? stock.price : stock.total
  if (offset < 0 || offset >= values.length) return null
  const value = values[offset]
  return Number.isFinite(value) && value > 0 ? value : null
}

/** 取指数收盘价；日历首日之前返回 null。 */
export function indexValue(
  close: Float32Array,
  start: number,
  i: number,
): number | null {
  const offset = i - start
  if (offset < 0 || offset >= close.length) return null
  const value = close[offset]
  return Number.isFinite(value) && value > 0 ? value : null
}

export function findStock(stocks: StocksData, code: string): StockSeries | undefined {
  const idx = stocks.codes.indexOf(code)
  return idx >= 0 ? stocks.series[idx] : undefined
}

export function stockName(stocks: StocksData, code: string): string {
  const idx = stocks.codes.indexOf(code)
  return idx >= 0 ? (stocks.names[idx] || code) : code
}

/** 最大回撤（正数，0.12 表示 12%）。 */
export function maxDrawdown(values: ArrayLike<number>): number {
  let peak = -Infinity
  let worst = 0
  for (let i = 0; i < values.length; i++) {
    const value = values[i]
    if (!Number.isFinite(value)) continue
    if (value > peak) peak = value
    if (peak > 0) {
      const drawdown = 1 - value / peak
      if (drawdown > worst) worst = drawdown
    }
  }
  return worst
}

/** 年化收益；样本太短返回 null，避免把一周行情放大成三位数。 */
export function annualize(totalReturn: number, tradingDays: number): number | null {
  if (tradingDays < 20) return null
  const years = tradingDays / 252
  if (1 + totalReturn <= 0) return -1
  return Math.pow(1 + totalReturn, 1 / years) - 1
}

/** 日收益标准差年化。 */
export function annualizedVol(returns: number[]): number | null {
  if (returns.length < 2) return null
  const mean = returns.reduce((sum, r) => sum + r, 0) / returns.length
  const variance =
    returns.reduce((sum, r) => sum + (r - mean) * (r - mean), 0) / (returns.length - 1)
  return Math.sqrt(variance) * Math.sqrt(252)
}

export function cumulativeReturns(values: number[]): number[] {
  const out: number[] = []
  for (let i = 1; i < values.length; i++) {
    const prev = values[i - 1]
    out.push(prev > 0 ? values[i] / prev - 1 : 0)
  }
  return out
}

export function round(value: number, digits = 4): number {
  const factor = 10 ** digits
  return Math.round(value * factor) / factor
}
