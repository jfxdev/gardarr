package mappers

import (
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
)

// ToCategoryResponse converts a category entity to a response model
func ToCategoryResponse(cat *entities.Category) models.CategoryResponse {
	return models.CategoryResponse{
		ID:                 cat.ID,
		Name:               cat.Name,
		DefaultTags:        cat.DefaultTags,
		DefaultDirectories: models.StringArray(cat.DefaultDirectories),
		PreferredWorkerID:  cat.PreferredWorkerID,
		MetadataSource:     DefaultMetadataSource(cat.MetadataSource),
		ReleaseType:        DefaultReleaseType(cat.ReleaseType),
		Color:              cat.Color,
		Icon:               cat.Icon,
		CreatedAt:          cat.CreatedAt,
		UpdatedAt:          cat.UpdatedAt,
	}
}

// DefaultMetadataSource falls back to "none" for an empty metadata source.
func DefaultMetadataSource(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

// validReleaseTypes mirrors the schema's oneof binding for release_type.
var validReleaseTypes = map[string]bool{
	"none": true, "movie": true, "series": true, "os": true, "game": true,
	"book": true, "music": true, "software": true, "audiobook": true,
	"comic": true, "course": true, "dataset": true, "rom": true,
	"podcast": true, "anime": true,
}

// DefaultReleaseType falls back to "none" for both an empty value and any
// value outside the schema's allowed set, guarding responses against stale
// release_type data left behind by a schema change or a direct DB edit.
func DefaultReleaseType(value string) string {
	if !validReleaseTypes[value] {
		return "none"
	}
	return value
}
