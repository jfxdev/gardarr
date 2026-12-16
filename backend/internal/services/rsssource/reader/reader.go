// Package reader defines what Gardarr needs from an external RSS reader, so
// that a new reader protocol is one more implementation of Reader and the
// grab logic never changes.
package reader

import (
	"context"
	"errors"
	"time"
)

// ErrItemNotFound is returned by GetItem when the reader has no such item.
var ErrItemNotFound = errors.New("item not found in the RSS reader")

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

// Reader is an RSS reader account.
type Reader interface {
	// Test checks the address and credentials.
	Test(ctx context.Context) error
	// ListFeeds lists the account's subscriptions, used to build rules.
	ListFeeds(ctx context.Context) ([]Feed, error)
	// ListTriggered lists up to n of the newest items the user marked with
	// trigger (a reader-specific selector such as a label).
	ListTriggered(ctx context.Context, trigger string, n int) ([]Item, error)
	// GetItem reads one item by ID, in any form the reader accepts.
	GetItem(ctx context.Context, itemID string) (*Item, error)
}

// Config is what a reader needs to connect.
type Config struct {
	BaseURL  string
	Username string
	Secret   string
}
