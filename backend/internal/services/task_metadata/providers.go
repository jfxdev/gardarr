package task_metadata

import (
	"context"
	"errors"
	"sort"
)

var (
	ErrProviderNotFound = errors.New("provider not found")
	// ErrProviderSelectionNotFound means the provider has no entry with the
	// requested ID: a caller mistake, unlike ErrProviderUnavailable.
	ErrProviderSelectionNotFound = errors.New("provider selection not found")
	ErrProviderImageInvalid      = errors.New("invalid provider image")
	// ErrProviderUnavailable wraps failures of the provider itself: an
	// unexpected HTTP status, a network error or a missing API key.
	ErrProviderUnavailable = errors.New("provider request failed")
)

type MetadataProviderSearchResult struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	ReleaseDate string `json:"release_date,omitempty"`
	Description string `json:"description,omitempty"`
	ImageID     string `json:"image_id,omitempty"`
	ImageURL    string `json:"image_url,omitempty"`
	// Platform is the system the entry was released on (TGDB only), e.g. "PC"
	Platform string `json:"platform,omitempty"`
	// CloseMatch is set by searches from a release name on results whose
	// title is close enough to the parsed title to apply (see TitleSimilarity)
	CloseMatch bool `json:"close_match,omitempty"`
}

type MetadataProviderSelection struct {
	ID          string
	Title       string
	ReleaseDate string
	Description string
	ImageID     string
	ImageURL    string
}

type MetadataProviderStatus struct {
	Provider string `json:"provider"`
	Active   bool   `json:"active"`
}

type MetadataProvider interface {
	Name() string
	Status(ctx context.Context) (*MetadataProviderStatus, error)
	Search(ctx context.Context, query string) ([]MetadataProviderSearchResult, error)
	Resolve(ctx context.Context, id string) (*MetadataProviderSelection, error)
	BuildImageURL(imageID string) (string, error)
	AllowedImageHosts() []string
}

type MetadataProviderRegistry struct {
	providers map[string]MetadataProvider
}

func NewMetadataProviderRegistry(providers ...MetadataProvider) *MetadataProviderRegistry {
	registry := &MetadataProviderRegistry{
		providers: make(map[string]MetadataProvider, len(providers)),
	}

	for _, provider := range providers {
		registry.providers[provider.Name()] = provider
	}

	return registry
}

func (r *MetadataProviderRegistry) Get(provider string) (MetadataProvider, bool) {
	result, ok := r.providers[provider]
	return result, ok
}

// Names returns the registered provider names in alphabetical order
func (r *MetadataProviderRegistry) Names() []string {
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
