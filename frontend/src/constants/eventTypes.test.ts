import { describe, expect, it } from 'vitest'
import { CLEANUP_DISK_EVENT_TYPES, CLEANUP_EVENT_TYPES, EVENT_TYPES_BY_GROUP, REPORT_EVENT_TYPES, TORRENT_EVENT_TYPES } from './eventTypes'

describe('event type groups', () => {
  it('keeps transfer reports out of the torrent group', () => {
    for (const type of REPORT_EVENT_TYPES) {
      expect(TORRENT_EVENT_TYPES).not.toContain(type)
    }
    expect(EVENT_TYPES_BY_GROUP.report).toEqual(REPORT_EVENT_TYPES)
  })
})

describe('cleanup event group', () => {
  it('keeps cleanup events out of the torrent group', () => {
    expect(EVENT_TYPES_BY_GROUP.cleanup).toEqual(CLEANUP_EVENT_TYPES)
    for (const type of CLEANUP_EVENT_TYPES) {
      expect(TORRENT_EVENT_TYPES).not.toContain(type)
      expect(EVENT_TYPES_BY_GROUP.all).toContain(type)
    }
  })
})

describe('detected issues event', () => {
  it('is a cleanup event about a whole worker', () => {
    expect(CLEANUP_EVENT_TYPES).toContain('cleanup.issues_detected')
    expect(CLEANUP_DISK_EVENT_TYPES).toContain('cleanup.issues_detected')
    expect(TORRENT_EVENT_TYPES).not.toContain('cleanup.issues_detected')
  })
})
