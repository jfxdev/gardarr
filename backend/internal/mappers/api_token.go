package mappers

import (
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
)

// ToAPITokenResponse converts an API token entity to its response model.
// The owner is included only when withOwner is true (admin view).
func ToAPITokenResponse(e *entities.APIToken, withOwner bool) models.APITokenResponse {
	resp := models.APITokenResponse{
		ID:         e.UUID.String(),
		Name:       e.Name,
		Prefix:     e.Prefix,
		Scope:      e.Scope,
		ExpiresAt:  e.ExpiresAt,
		Expired:    e.IsExpired(),
		LastUsedAt: e.LastUsedAt,
		LastUsedIP: e.LastUsedIP,
		CreatedAt:  e.CreatedAt,
	}
	if withOwner && e.Owner != nil {
		resp.Owner = &models.APITokenOwnerResponse{
			UUID:     e.Owner.UUID.String(),
			Username: e.Owner.Username,
			Email:    e.Owner.Email,
		}
	}
	return resp
}
