import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

import { beforeAll, describe, expect, it, vi } from 'vitest'

import { loadCalendar, loadIndex, loadManifest, loadStocks } from '@/data/decode'

const dataDir = join(process.cwd(), 'public', 'data')
const ready = existsSync(join(dataDir, 'manifest.json'))

// decode.ts 用 document.baseURI 拼数据地址；这里把 fetch 指到本地 public/data。
beforeAll(() => {
  vi.stubGlobal('document', { baseURI: 'http://localhost/' })
  vi.stubGlobal('fetch', async (input: string | URL | Request) => {
    const url = new URL(String(input))
    const rel = decodeURIComponent(url.pathname)
      .replace(/^\//, '')
      .replace(/^data\//, '')
    const file = join(dataDir, rel)
    if (!existsSync(file)) {
      return new Response('not found', { status: 404 })
    }
    return new Response(readFileSync(file), { status: 200 })
  })
})

describe.skipIf(!ready)('decode 数据集加载', () => {
  it('manifest 按 JSON 解析（不是 MessagePack）', async () => {
    const manifest = await loadManifest()
    expect(manifest.schema).toBe(1)
    expect(manifest.asOf).toBeGreaterThan(20200101)
    expect(manifest.indices.length).toBe(7)
    expect(manifest.calendar).toBe('calendar.msgpack')
    expect(manifest.stocks).toBe('stocks.msgpack')
  })

  it('日历与个股面板解码正确', async () => {
    const manifest = await loadManifest()
    const calendar = await loadCalendar(manifest)
    expect(calendar.length).toBeGreaterThan(1000)
    expect(calendar[0]).toBe(manifest.start)
    expect(calendar[calendar.length - 1]).toBe(manifest.asOf)

    const stocks = await loadStocks(manifest)
    expect(stocks.codes.length).toBeGreaterThan(200)
    expect(stocks.names.length).toBe(stocks.codes.length)
    expect(stocks.series.length).toBe(stocks.codes.length)
    for (const series of stocks.series.slice(0, 5)) {
      expect(series.price.length).toBeGreaterThan(0)
      expect(series.price[0]).toBeGreaterThan(0)
      expect(Number.isFinite(series.price[series.price.length - 1])).toBe(true)
      expect(series.total.every(Number.isFinite)).toBe(true)
    }
  })

  it('指数文件能用 manifest 里的相对路径加载', async () => {
    const manifest = await loadManifest()
    for (const entry of manifest.indices) {
      expect(entry.file, entry.code).not.toContain('\\')
      const index = await loadIndex(entry)
      expect(index.code).toBe(entry.code)
      expect(index.bars.close.length).toBeGreaterThan(0)
      expect(index.events.length).toBe(entry.eventCount)
      if (index.events.length) {
        expect(index.events[0].effectiveDate).toBeGreaterThan(20200101)
      }
    }
  })
})
