/** 数字与日期格式化。收益一律用比率表示（0.0123 = 1.23%）。 */

const EMPTY = '—'

export function isNil(value: number | null | undefined): boolean {
  return value === null || value === undefined || Number.isNaN(value)
}

export function fmtInt(value: number | null | undefined): string {
  if (isNil(value)) return EMPTY
  return Math.round(value as number).toLocaleString('zh-CN')
}

export function fmtPrice(value: number | null | undefined, digits = 2): string {
  if (isNil(value)) return EMPTY
  return (value as number).toLocaleString('zh-CN', {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  })
}

export function fmtPct(value: number | null | undefined, digits = 2): string {
  if (isNil(value)) return EMPTY
  return `${((value as number) * 100).toFixed(digits)}%`
}

export function fmtPctSigned(value: number | null | undefined, digits = 2): string {
  if (isNil(value)) return EMPTY
  const pct = (value as number) * 100
  return `${pct > 0 ? '+' : ''}${pct.toFixed(digits)}%`
}

/** 比率 -> 带符号的 bp 文本。 */
export function fmtBps(value: number | null | undefined, digits = 0): string {
  if (isNil(value)) return EMPTY
  const bps = (value as number) * 10000
  return `${bps > 0 ? '+' : ''}${bps.toFixed(digits)}bp`
}

export function fmtWeight(value: number | null | undefined, digits = 2): string {
  if (isNil(value)) return EMPTY
  return `${(value as number).toFixed(digits)}%`
}

export function dateToIso(value: number): string {
  const year = Math.floor(value / 10000)
  const month = Math.floor(value / 100) % 100
  const day = value % 100
  return `${year}-${String(month).padStart(2, '0')}-${String(day).padStart(2, '0')}`
}

export function fmtDate(value: number | null | undefined): string {
  if (!value) return EMPTY
  return dateToIso(value)
}

export function shortDate(value: number): string {
  const month = Math.floor(value / 100) % 100
  const day = value % 100
  return `${String(month).padStart(2, '0')}-${String(day).padStart(2, '0')}`
}

/** 页面上所有时间统一按北京时间（UTC+8）展示，避免浏览器所在时区影响。 */
export const DISPLAY_TIME_ZONE = 'Asia/Shanghai'

export function fmtDateTime(value: string | null | undefined): string {
  if (!value) return EMPTY
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value.replace('T', ' ').slice(0, 16)
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: DISPLAY_TIME_ZONE,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  }).formatToParts(date)
  const get = (type: string) => parts.find((part) => part.type === type)?.value ?? ''
  return `${get('year')}-${get('month')}-${get('day')} ${get('hour')}:${get('minute')}`
}

export type Tone = 'up' | 'down' | 'flat' | 'mute'

export function toneOf(value: number | null | undefined): Tone {
  if (isNil(value)) return 'mute'
  const num = value as number
  if (num > 0) return 'up'
  if (num < 0) return 'down'
  return 'flat'
}

export function toneClass(value: number | null | undefined): string {
  const tone = toneOf(value)
  if (tone === 'up') return 'text-up'
  if (tone === 'down') return 'text-down'
  if (tone === 'flat') return 'text-ink-soft'
  return 'text-ink-mute'
}

export function toneBg(value: number | null | undefined): string {
  const tone = toneOf(value)
  if (tone === 'up') return 'bg-up/10 text-up'
  if (tone === 'down') return 'bg-down/10 text-down'
  return 'bg-brand-soft text-ink-soft'
}
