// Package reader defines what Gardarr needs from an external RSS reader, so
// that a new reader protocol is one more implementation of Reader and the
// grab logic never changes.
package reader

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrItemNotFound is returned by GetItem when the reader has no such item.
	ErrItemNotFound = errors.New("item not found in the RSS reader")
	// ErrInvalidItemID is returned for an item ID the reader cannot accept.
	ErrInvalidItemID = errors.New("invalid item ID")
	// ErrUnavailable wraps failures to reach or understand the reader, so
	// callers can tell them apart from Gardarr's own failures.
	ErrUnavailable = errors.New("RSS reader request failed")
)

// Feed is a subscription of the reader account.
type Feed struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Item is one article of the reader. ID is canonical for the reader, so the
// same article always yields the same ID whichever trigger found it.
type Item struct {
	ID        string
	FeedID    string
	FeedTitle string
	Title     string
	Link      string
	Content   string
	Published time.Time
}

// TriggerVariant is one stream the poll trigger reads. Profile is empty for
// the base trigger, or the quality profile a variant asks for (for example
// the label "gardarr:1080p" asks for "1080p").
type TriggerVariant struct {
	Stream  string
	Profile string
}

// Reader is an RSS reader account.
type Reader interface {
	// Test checks the address and credentials.
	Test(ctx context.Context) error
	// ListFeeds lists the account's subscriptions, used to build rules.
	ListFeeds(ctx context.Context) ([]Feed, error)
	// ListTriggered lists up to n of the newest items the user marked with
	// trigger (a reader-specific selector such as a label).
	ListTriggered(ctx context.Context, trigger string, n int) ([]Item, error)
	// ListTriggerVariants returns the streams polled for trigger: the trigger
	// itself first, then any variant that names a quality profile.
	ListTriggerVariants(ctx context.Context, trigger string) ([]TriggerVariant, error)
	// GetItem reads one item by ID, in any form the reader accepts.
	GetItem(ctx context.Context, itemID string) (*Item, error)
}

// Config is what a reader needs to connect.
type Config struct {
	BaseURL  string
	Username string
	Secret   string
}
