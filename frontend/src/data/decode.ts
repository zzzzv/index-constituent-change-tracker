/** 静态数据集解码：manifest、交易日历、个股面板、单指数文件。 */

import { decode } from '@msgpack/msgpack'

export interface IndexEntry {
  code: string
  name: string
  /** 所属指数系列（指数公司），首页按此分组；旧数据集没有该字段。 */
  family?: string
  file: string
  hasWeights: boolean
  eventCount: number
  fundCount: number
  firstEvent?: number
  lastEvent?: number
  warnings?: string[]
}

export interface Manifest {
  schema: number
  generatedAt: string
  asOf: number
  start: number
  calendar: string
  stocks: string
  funds: string
  indices: IndexEntry[]
  warnings: string[]
}

/** 挂钩同一指数的基金或港股 ETF。 */
export interface Fund {
  code: string
  name: string
  market: 'hk' | 'sh' | 'sz' | 'of'
  kind: string
  index: string
  indexName?: string
  company?: string
  currency?: string
  size?: number
  since?: number
  counters?: number
}

export interface FundsData {
  v: number
  asOf: number
  updatedAt?: string
  indices: Record<string, Fund[]>
}

export interface Member {
  code: string
  name: string
  weight: number
}

export interface Snapshot {
  asOf: number
  weights: Record<string, number>
  names?: Record<string, string>
  groups?: Record<string, string>
}

export interface Event {
  id: string
  indexCode: string
  kind: 'quarterly' | 'thematic' | 'semi-annual' | 'adhoc'
  announceDate: number
  calcDate: number
  effectiveDate: number
  effectiveInferred?: boolean
  weightOnly?: boolean
  added: Member[]
  removed: Member[]
  before?: Snapshot
  after?: Snapshot
  source: string
}

export interface IndexData {
  v: number
  code: string
  name: string
  bars: { start: number; close: Float32Array }
  events: Event[]
}

export interface StockSeries {
  start: number
  lastReal: number
  price: Float32Array
  total: Float32Array
}

export interface StocksData {
  v: number
  codes: string[]
  names: string[]
  series: StockSeries[]
}

const cache = new Map<string, Promise<unknown>>()

/**
 * 数据集根地址。构建时设置 VITE_DATA_BASE 表示数据托管在别处
 * （如 Cloudflare R2 公开桶的自定义域名），页面部署后数据更新无需重建；
 * 留空则读同目录下的 data/，供 `ict serve` 的离线模式与本地开发使用。
 */
const DATA_BASE = (import.meta.env.VITE_DATA_BASE ?? '').trim()

function dataUrl(path: string): string {
  const rel = path.replace(/^\/+/, '')
  if (DATA_BASE) {
    return new URL(rel, DATA_BASE.endsWith('/') ? DATA_BASE : `${DATA_BASE}/`).toString()
  }
  return new URL(`data/${rel}`, document.baseURI).toString()
}

async function fetchBinary(url: string): Promise<ArrayBuffer> {
  const resp = await fetch(url, { cache: 'no-cache' })
  if (!resp.ok) {
    throw new Error(`${url} 返回 HTTP ${resp.status}`)
  }
  return resp.arrayBuffer()
}

function loadMsgpack<T>(path: string, transform: (raw: Record<string, unknown>) => T): Promise<T> {
  const url = dataUrl(path)
  let pending = cache.get(url) as Promise<T> | undefined
  if (!pending) {
    pending = fetchBinary(url)
      .then((buf) => decode(buf) as Record<string, unknown>)
      .then(transform)
    cache.set(url, pending)
    pending.catch(() => cache.delete(url))
  }
  return pending
}

/** manifest 是 JSON，其余数据集是 MessagePack，不能混用解码器。 */
function loadJson<T>(path: string, transform: (raw: Record<string, unknown>) => T): Promise<T> {
  const url = dataUrl(path)
  let pending = cache.get(url) as Promise<T> | undefined
  if (!pending) {
    pending = fetch(url, { cache: 'no-cache' })
      .then(async (resp) => {
        if (!resp.ok) {
          throw new Error(`${url} 返回 HTTP ${resp.status}`)
        }
        return (await resp.json()) as Record<string, unknown>
      })
      .then(transform)
    cache.set(url, pending)
    pending.catch(() => cache.delete(url))
  }
  return pending
}

/**
 * 复制成独立的 Uint8Array。浏览器里 msgpack 的 bin 是 Uint8Array，
 * Node 里是 Buffer，而 Buffer.slice() 返回视图（byteOffset 可能非零），
 * 直接用 copy.buffer 构造 TypedArray 会读错内存。
 */
function toBytes(raw: unknown): Uint8Array {
  const view = raw as Uint8Array
  const copy = new Uint8Array(view.byteLength)
  copy.set(view)
  return copy
}

function toInt32(raw: unknown): Int32Array {
  const copy = toBytes(raw)
  return new Int32Array(copy.buffer, 0, copy.byteLength >>> 2)
}

function toFloat32(raw: unknown): Float32Array {
  const copy = toBytes(raw)
  return new Float32Array(copy.buffer, 0, copy.byteLength >>> 2)
}

function asMembers(raw: unknown): Member[] {
  if (!Array.isArray(raw)) return []
  return raw.map((item) => {
    const m = item as Record<string, unknown>
    return {
      code: String(m.code ?? ''),
      name: String(m.name ?? ''),
      weight: Number(m.weight ?? 0),
    }
  })
}

export function normalizeEvent(raw: Record<string, unknown>): Event {
  return {
    id: String(raw.id ?? ''),
    indexCode: String(raw.indexCode ?? ''),
    kind: (raw.kind === 'thematic'
      ? 'thematic'
      : raw.kind === 'semi-annual'
        ? 'semi-annual'
        : raw.kind === 'adhoc'
          ? 'adhoc'
          : 'quarterly') as Event['kind'],
    announceDate: Number(raw.announceDate ?? 0),
    calcDate: Number(raw.calcDate ?? 0),
    effectiveDate: Number(raw.effectiveDate ?? 0),
    effectiveInferred: Boolean(raw.effectiveInferred),
    weightOnly: Boolean(raw.weightOnly),
    added: asMembers(raw.added),
    removed: asMembers(raw.removed),
    before: raw.before ? (raw.before as Snapshot) : undefined,
    after: raw.after ? (raw.after as Snapshot) : undefined,
    source: String(raw.source ?? ''),
  }
}

export function loadManifest(): Promise<Manifest> {
  return loadJson('manifest.json', (raw) => ({
    schema: Number(raw.schema ?? 0),
    generatedAt: String(raw.generatedAt ?? ''),
    asOf: Number(raw.asOf ?? 0),
    start: Number(raw.start ?? 0),
    calendar: String(raw.calendar ?? 'calendar.msgpack'),
    stocks: String(raw.stocks ?? 'stocks.msgpack'),
    funds: String(raw.funds ?? 'funds.json'),
    indices: (raw.indices as IndexEntry[]) ?? [],
    warnings: (raw.warnings as string[]) ?? [],
  }))
}

function asFunds(raw: unknown): Record<string, Fund[]> {
  const out: Record<string, Fund[]> = {}
  if (!raw || typeof raw !== 'object') return out
  for (const [code, list] of Object.entries(raw as Record<string, unknown>)) {
    if (!Array.isArray(list)) continue
    out[code] = list.map((item) => {
      const f = item as Record<string, unknown>
      return {
        code: String(f.code ?? ''),
        name: String(f.name ?? ''),
        market: String(f.market ?? 'of') as Fund['market'],
        kind: String(f.kind ?? '指数'),
        index: String(f.index ?? code),
        indexName: f.indexName ? String(f.indexName) : undefined,
        company: f.company ? String(f.company) : undefined,
        currency: f.currency ? String(f.currency) : undefined,
        size: f.size === undefined ? undefined : Number(f.size),
        since: f.since === undefined ? undefined : Number(f.since),
        counters: f.counters === undefined ? undefined : Number(f.counters),
      }
    })
  }
  return out
}

export function loadFunds(manifest: Manifest): Promise<FundsData> {
  return loadJson(manifest.funds, (raw) => ({
    v: Number(raw.v ?? 0),
    asOf: Number(raw.asOf ?? 0),
    updatedAt: raw.updatedAt ? String(raw.updatedAt) : undefined,
    indices: asFunds(raw.indices),
  }))
}

export function loadCalendar(manifest: Manifest): Promise<number[]> {
  return loadMsgpack(manifest.calendar, (raw) => Array.from(toInt32(raw.dates)))
}

export function loadIndex(entry: IndexEntry): Promise<IndexData> {
  return loadMsgpack(entry.file, (raw) => {
    const bars = raw.bars as Record<string, unknown>
    return {
      v: Number(raw.v ?? 0),
      code: String(raw.code ?? entry.code),
      name: String(raw.name ?? entry.name),
      bars: {
        start: Number(bars.start ?? 0),
        close: toFloat32(bars.close),
      },
      events: Array.isArray(raw.events)
        ? raw.events.map((ev) => normalizeEvent(ev as Record<string, unknown>))
        : [],
    }
  })
}

export function loadStocks(manifest: Manifest): Promise<StocksData> {
  return loadMsgpack(manifest.stocks, (raw) => ({
    v: Number(raw.v ?? 0),
    codes: (raw.codes as string[]) ?? [],
    names: (raw.names as string[]) ?? [],
    series: ((raw.series as Record<string, unknown>[]) ?? []).map((col) => ({
      start: Number(col.start ?? 0),
      lastReal: Number(col.lastReal ?? 0),
      price: toFloat32(col.price),
      total: toFloat32(col.total),
    })),
  }))
}
