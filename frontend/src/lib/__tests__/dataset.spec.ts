import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

import { decode } from '@msgpack/msgpack'
import { describe, expect, it } from 'vitest'

import type { Event, IndexData, Manifest, StocksData } from '@/data/decode'
import { normalizeEvent } from '@/data/decode'
import { analyzeEventPerformance, simulateCounterfactual } from '@/lib/analysis'

const dataDir = join(process.cwd(), 'public', 'data')
const manifestPath = join(dataDir, 'manifest.json')

function loadJson<T>(path: string): T {
  return JSON.parse(readFileSync(path, 'utf8')) as T
}

function loadMsgpack<T>(path: string): T {
  return decode(readFileSync(join(dataDir, path))) as T
}

/**
 * 复制成独立的 Uint8Array。Node 的 msgpack 会把 bin 解码成 Buffer，
 * 而 Buffer.slice() 返回视图（可能带非零 byteOffset），不能直接当 TypedArray 的底层。
 */
function toBytes(value: unknown): Uint8Array {
  const view = value as Uint8Array
  const copy = new Uint8Array(view.byteLength)
  copy.set(view)
  return copy
}

function loadStocks(manifest: Manifest): StocksData {
  const raw = loadMsgpack<Record<string, unknown>>(manifest.stocks)
  const series = raw.series as Record<string, unknown>[]
  const toF32 = (value: unknown) => {
    const copy = toBytes(value)
    return new Float32Array(copy.buffer, 0, copy.byteLength >>> 2)
  }
  return {
    v: Number(raw.v ?? 0),
    codes: raw.codes as string[],
    names: raw.names as string[],
    series: series.map((col) => ({
      start: Number(col.start ?? 0),
      lastReal: Number(col.lastReal ?? 0),
      price: toF32(col.price),
      total: toF32(col.total),
    })),
  }
}

function loadCalendar(manifest: Manifest): number[] {
  const raw = loadMsgpack<{ dates: Uint8Array }>(manifest.calendar)
  const copy = toBytes(raw.dates)
  return Array.from(new Int32Array(copy.buffer, 0, copy.byteLength >>> 2))
}

function loadIndex(entry: Manifest['indices'][number]): IndexData {
  const raw = loadMsgpack<Record<string, unknown>>(entry.file)
  const bars = raw.bars as Record<string, unknown>
  const copy = toBytes(bars.close)
  return {
    v: Number(raw.v ?? 0),
    code: String(raw.code ?? entry.code),
    name: String(raw.name ?? entry.name),
    bars: { start: Number(bars.start ?? 0), close: new Float32Array(copy.buffer, 0, copy.byteLength >>> 2) },
    events: (raw.events as Record<string, unknown>[]).map(normalizeEvent),
  }
}

const ready = existsSync(manifestPath)

describe.skipIf(!ready)('真实数据集', () => {
  const manifest = ready ? loadJson<Manifest>(manifestPath) : null
  const calendar = manifest ? loadCalendar(manifest) : []
  const stocks = manifest ? loadStocks(manifest) : null

  it('覆盖恒生与中证共 7 个指数且日历非空', () => {
    expect(manifest!.indices.map((entry) => entry.code).sort()).toEqual(
      ['HSI', 'HSCEI', 'HSTECH', 'HSIII', 'HSHCI', '931573', '931637'].sort(),
    )
    expect(calendar.length).toBeGreaterThan(1000)
    expect(stocks!.codes.length).toBeGreaterThan(200)
  })

  it('每个指数都有行情，且波幅有限', () => {
    for (const entry of manifest!.indices) {
      const index = loadIndex(entry)
      expect(index.bars.close.length, entry.code).toBe(calendar.length - index.bars.start)
      expect(index.events.length, entry.code).toBe(entry.eventCount)
      const last = index.bars.close[index.bars.close.length - 1]
      expect(last).toBeGreaterThan(100)
      expect(last).toBeLessThan(100000)
    }
  })

  it('冻结组合的权重和为 1、路径有限', () => {
    let checked = 0
    for (const entry of manifest!.indices) {
      if (!entry.hasWeights) continue
      const index = loadIndex(entry)
      for (const event of index.events) {
        if (event.kind !== 'quarterly' || !event.before) continue
        const result = simulateCounterfactual(event, calendar, index.bars.close, index.bars.start, stocks!)
        expect(result, event.id).not.toBeNull()
        const startSum = result!.holdings.reduce((sum, holding) => sum + holding.startWeight, 0)
        const endSum = result!.holdings.reduce((sum, holding) => sum + holding.endWeight, 0)
        expect(startSum, event.id).toBeCloseTo(1, 6)
        expect(endSum, event.id).toBeCloseTo(1, 6)
        expect(result!.simulated[0], event.id).toBe(100)
        expect(result!.simulated.every(Number.isFinite), event.id).toBe(true)
        if (result!.days > 0) {
          expect(result!.metrics!.excess, event.id).toBeGreaterThan(-2)
          expect(result!.metrics!.excess, event.id).toBeLessThan(2)
        }
        checked++
      }
    }
    expect(checked).toBeGreaterThan(60)
  })

  it('事件成分曲线与指数曲线长度一致', () => {
    let checked = 0
    for (const entry of manifest!.indices) {
      const index = loadIndex(entry)
      for (const event of index.events) {
        const result = analyzeEventPerformance(
          event,
          calendar,
          index.bars.close,
          index.bars.start,
          stocks!,
          'price',
        )
        expect(result, event.id).not.toBeNull()
        expect(result!.indexCurve.length, event.id).toBe(result!.dates.length)
        for (const group of [result!.added, result!.removed]) {
          for (const member of group.members) {
            expect(member.curve.length, `${event.id} ${member.code}`).toBe(result!.dates.length)
            expect(Number.isFinite(member.sinceReturn), `${event.id} ${member.code}`).toBe(true)
          }
          if (group.equalCurve.length) {
            expect(group.equalCurve.length).toBe(result!.dates.length)
          }
        }
        checked++
      }
    }
    expect(checked).toBeGreaterThan(80)
  })

  it('事件成员代码都是 5 位数字', () => {
    for (const entry of manifest!.indices) {
      const index = loadIndex(entry)
      for (const event of index.events) {
        const members: Event['added'] = [...event.added, ...event.removed]
        for (const member of members) {
          expect(member.code, event.id).toMatch(/^\d{5}$/)
          expect(member.name.trim(), `${event.id} ${member.code}`).not.toBe('')
        }
      }
    }
  })
})
