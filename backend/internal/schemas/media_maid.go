package schemas

import "github.com/jfxdev/gardarr/internal/entities"

// MediaMaidUpdateRequest carries only the fields the caller wants to change.
// An empty or missing token keeps the stored one.
type MediaMaidUpdateRequest struct {
	Enabled       *bool                             `json:"enabled"`
	URL           *string                           `json:"url" binding:"omitempty,max=500"`
	Token         *string                           `json:"token"`
	CategoryKinds *[]entities.MediaMaidCategoryKind `json:"category_kinds"`
	PathMappings  *[]entities.MediaMaidPathMapping  `json:"path_mappings"`
}
