package entities

// WorkerCategory is a category as registered on one worker's qBittorrent
// server, by its exact name.
type WorkerCategory struct {
	Name     string `json:"name"`
	SavePath string `json:"save_path"`
	// Torrents counts the worker's torrents whose category is exactly Name.
	Torrents int `json:"torrents"`
	// Untrimmed marks a name with leading or trailing whitespace.
	Untrimmed bool `json:"untrimmed"`
}

// WorkerTag is a tag as registered on one worker's qBittorrent server, by
// its exact name.
type WorkerTag struct {
	Name string `json:"name"`
	// Untrimmed marks a name with leading or trailing whitespace.
	Untrimmed bool `json:"untrimmed"`
}

// WorkerLabelDeletion reports a removal of categories or tags from one
// worker, as verified by listing them again afterwards.
type WorkerLabelDeletion struct {
	WorkerID string `json:"worker_id"`
	// Deleted lists the requested names that are gone.
	Deleted []string `json:"deleted"`
	// NotFound lists the requested names the worker did not have.
	NotFound []string `json:"not_found"`
	// AlsoRemoved lists names that were not requested but disappeared too,
	// such as subcategories or a name qBittorrent considered equal.
	AlsoRemoved []string `json:"also_removed"`
	// Failed maps a requested name to why it was refused or is still there.
	Failed map[string]string `json:"failed"`
}

// DefaultTagsResult reports how a category's default tags were applied to
// the existing torrents of each worker.
type DefaultTagsResult struct {
	Category string              `json:"category"`
	Tags     []string            `json:"tags"`
	Workers  []WorkerDefaultTags `json:"workers"`
}

// WorkerDefaultTags is DefaultTagsResult for a single worker. Error is set
// when the worker could not be processed at all.
type WorkerDefaultTags struct {
	WorkerID  string              `json:"worker_id"`
	Matched   int                 `json:"matched"`
	Updated   []TaggedTorrent     `json:"updated"`
	Unchanged int                 `json:"unchanged"`
	Skipped   []SkippedTorrentTag `json:"skipped"`
	Failed    []FailedTorrent     `json:"failed"`
	Error     string              `json:"error,omitempty"`
}

// TaggedTorrent is a torrent that received the tags in Added.
type TaggedTorrent struct {
	Hash  string   `json:"hash"`
	Name  string   `json:"name"`
	Added []string `json:"added"`
}

// SkippedTorrentTag is a default tag left off a torrent, for example
// because the torrent already holds another value of the same scope.
type SkippedTorrentTag struct {
	Hash   string `json:"hash"`
	Name   string `json:"name"`
	Tag    string `json:"tag"`
	Reason string `json:"reason"`
}

// FailedTorrent is a torrent whose update failed or could not be verified.
type FailedTorrent struct {
	Hash  string `json:"hash"`
	Name  string `json:"name"`
	Error string `json:"error"`
}
