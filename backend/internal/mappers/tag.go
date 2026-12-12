package mappers

import (
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
)

// ToTagResponse converts a tag entity to a response model
func ToTagResponse(t *entities.Tag, usageCount int) models.TagResponse {
	return models.TagResponse{
		ID:         t.ID,
		Name:       t.Name,
		Kind:       models.TagKind(t.Kind),
		Color:      t.Color,
		Icon:       t.Icon,
		UsageCount: usageCount,
		CreatedAt:  t.CreatedAt,
		UpdatedAt:  t.UpdatedAt,
	}
}
