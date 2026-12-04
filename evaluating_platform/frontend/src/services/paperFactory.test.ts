import { describe, expect, it } from 'vitest'
import {
  formatBytes,
  paperJobStageIndex,
  paperJobStatusMeta,
  paperLicenseMeta,
  paperPathMeta,
} from './paperFactory'

describe('paperFactory helpers', () => {
  it('formats license badges accurately', () => {
    expect(paperLicenseMeta('pass', 'MIT')).toEqual({ color: 'green', label: '放行 · MIT' })
    expect(paperLicenseMeta('reject', 'CC-BY-NC-4.0')).toEqual({ color: 'red', label: '拦截 · CC-BY-NC-4.0' })
    expect(paperLicenseMeta('review', 'UNKNOWN')).toEqual({ color: 'gold', label: '待核查协议' })
  })

  it('maps recommended paths and job stages', () => {
    expect(paperPathMeta('path_a').label).toContain('Path A')
    expect(paperPathMeta('path_b').label).toContain('Path B')
    expect(paperJobStageIndex('extract_generate', 'running')).toBe(1)
    expect(paperJobStageIndex('preflight_canary', 'awaiting_review')).toBe(3)
    expect(paperJobStageIndex('fetch_triage', 'submitted')).toBe(4)
    expect(paperJobStatusMeta('awaiting_review').label).toBe('待确认送审')
  })

  it('formats byte sizes cleanly', () => {
    expect(formatBytes(0)).toBe('—')
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(15360)).toBe('15.0 KB')
    expect(formatBytes(2 * 1024 * 1024)).toBe('2.00 MB')
  })
})
