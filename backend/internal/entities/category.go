package entities

import "time"

type Category struct {
	ID                 string
	Name               string
	DefaultTags        []string
	DefaultDirectories []string
	PreferredWorkerID  string
	MetadataSource     string
	ReleaseType        string
	Color              string // Optional color for frontend display
	Icon               string // Optional icon for frontend display
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// CategoryPatch lists the category fields to change. Nil slices/pointers and
// empty strings mean "leave as is", so concurrent updates of different fields
// never overwrite each other with a stale read. Name and ID are immutable.
type CategoryPatch struct {
	DefaultTags        []string
	DefaultDirectories []string
	PreferredWorkerID  *string
	MetadataSource     string
	ReleaseType        string
	Color              string
	Icon               string
}
