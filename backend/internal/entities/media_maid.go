package entities

import "time"

// Media Maid identifies a download as one of these kinds.
const (
	MediaMaidKindMovie   = "movie"
	MediaMaidKindEpisode = "episode"
)

// MediaMaidCategoryKind maps a qBittorrent category to the kind Media Maid
// organizes it as. Categories without a mapping are never sent.
type MediaMaidCategoryKind struct {
	Category string `json:"category"`
	Kind     string `json:"kind"`
}

// MediaMaidPathMapping rewrites a worker path prefix into the path the Media
// Maid container sees, for setups where the two mount downloads differently.
type MediaMaidPathMapping struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// MediaMaidConfig is the Media Maid integration. The token is encrypted at
// rest and deliberately absent from API response types.
type MediaMaidConfig struct {
	Enabled        bool
	URL            string
	EncryptedToken string
	CategoryKinds  []MediaMaidCategoryKind
	PathMappings   []MediaMaidPathMapping
	UpdatedAt      time.Time
}
