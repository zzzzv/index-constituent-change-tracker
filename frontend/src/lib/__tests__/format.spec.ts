import { describe, expect, it } from 'vitest'

import { fmtDateTime } from '../format'

describe('fmtDateTime', () => {
  it('按北京时间展示，而不是 UTC', () => {
    expect(fmtDateTime('2026-12-08T15:40:00Z')).toBe('2026-12-08 23:40')
  })

  it('跨日时日期跟着北京时间走', () => {
    expect(fmtDateTime('2026-12-08T16:30:00Z')).toBe('2026-12-09 00:30')
  })

  it('空值与非法值有兜底', () => {
    expect(fmtDateTime('')).toBe('—')
    expect(fmtDateTime('2026-12-08T15:40:00+08:00')).toBe('2026-12-08 15:40')
    expect(fmtDateTime('not-a-date')).toBe('not-a-date')
  })
})
