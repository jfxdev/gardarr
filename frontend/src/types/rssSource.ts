export type RSSSourceKind = 'greader'

export type RSSGrabStatus = 'sent' | 'duplicate' | 'no_magnet' | 'no_rule' | 'failed' | 'processing'

export interface RSSSource {
  id: string
  name: string
  kind: RSSSourceKind
  base_url: string
  username: string
  secret_configured: boolean
  trigger: string
  poll_interval_seconds: number
  enabled: boolean
  last_polled_at: string | null
  last_error: string
  created_at: string
  updated_at: string
}

export interface RSSSourceInput {
  name?: string
  kind?: RSSSourceKind
  base_url?: string
  username?: string
  secret?: string
  trigger?: string
  poll_interval_seconds?: number
  enabled?: boolean
}

export interface RSSSourceFeed {
  id: string
  title: string
  url: string
}

export interface RSSSourceRule {
  id: string
  source_id: string
  feed_id: string
  feed_title: string
  worker_id: string
  category: string
  tags: string[]
  enabled: boolean
}

export interface RSSSourceRuleInput {
  feed_id?: string
  feed_title?: string
  worker_id?: string
  category?: string
  tags?: string[]
  enabled?: boolean
}

export interface RSSSourceGrab {
  id: string
  source_id: string
  item_id: string
  feed_id: string
  title: string
  magnet_uri: string
  worker_id: string | null
  status: RSSGrabStatus
  error: string
  trigger: 'poll' | 'push'
  created_at: string
}

export interface RSSSourceGrabResult {
  status: RSSGrabStatus
  grab: RSSSourceGrab
}
