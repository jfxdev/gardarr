export type MediaMaidKind = 'movie' | 'episode'

export interface MediaMaidCategoryKind {
  category: string
  kind: MediaMaidKind
}

export interface MediaMaidPathMapping {
  from: string
  to: string
}

export interface MediaMaidSettings {
  enabled: boolean
  url: string
  token_configured: boolean
  category_kinds: MediaMaidCategoryKind[]
  path_mappings: MediaMaidPathMapping[]
  updated_at: string
}

/** Fields left out keep their stored value; an empty token keeps the stored token. */
export interface MediaMaidSettingsInput {
  enabled?: boolean
  url?: string
  token?: string
  category_kinds?: MediaMaidCategoryKind[]
  path_mappings?: MediaMaidPathMapping[]
}
