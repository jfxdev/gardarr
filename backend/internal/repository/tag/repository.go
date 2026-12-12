package tag

import (
	"context"
	"errors"
	"strings"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"gorm.io/gorm"
)

// Sentinel errors returned by tag repository methods; callers should match
// them with errors.Is rather than comparing error strings.
var (
	ErrTagAlreadyExists = errors.New("tag already exists")
	ErrTagNotFound      = errors.New("tag not found")
)

type Repository struct {
	db *database.Database
}

func NewRepository(db *database.Database) *Repository {
	return &Repository{
		db: db,
	}
}

// CreateTag inserts a new tag into the database.
func (r *Repository) CreateTag(ctx context.Context, tag entities.Tag) (*entities.Tag, error) {
	model := &models.Tag{
		ID:    tag.ID,
		Name:  tag.Name,
		Kind:  models.TagKind(tag.Kind),
		Color: tag.Color,
		Icon:  tag.Icon,
	}

	if err := r.db.DB.WithContext(ctx).Create(model).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, ErrTagAlreadyExists
		}

		return nil, err
	}

	return toTag(*model), nil
}

// ListTags retrieves every locally-stored tag.
func (r *Repository) ListTags(ctx context.Context) ([]*entities.Tag, error) {
	var rows []models.Tag
	if err := r.db.DB.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}

	result := make([]*entities.Tag, len(rows))
	for i, item := range rows {
		result[i] = toTag(item)
	}

	return result, nil
}

// GetTagByID retrieves a single tag by its ID.
func (r *Repository) GetTagByID(ctx context.Context, id string) (*entities.Tag, error) {
	var model models.Tag
	if err := r.db.DB.WithContext(ctx).Where("id = ?", id).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTagNotFound
		}
		return nil, err
	}

	return toTag(model), nil
}

// GetTagByName retrieves a single tag by its kind and name.
func (r *Repository) GetTagByName(ctx context.Context, kind entities.TagKind, name string) (*entities.Tag, error) {
	var model models.Tag
	if err := r.db.DB.WithContext(ctx).Where("kind = ? AND name = ?", string(kind), name).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTagNotFound
		}
		return nil, err
	}

	return toTag(model), nil
}

// PatchTag writes only the fields set in patch, so a concurrent update of
// another field is never overwritten with a stale value.
func (r *Repository) PatchTag(ctx context.Context, id string, patch entities.TagPatch) (*entities.Tag, error) {
	updates := map[string]interface{}{}
	if patch.Color != nil {
		updates["color"] = *patch.Color
	}
	if patch.Icon != nil {
		updates["icon"] = *patch.Icon
	}
	if len(updates) == 0 {
		return r.GetTagByID(ctx, id)
	}

	result := r.db.DB.WithContext(ctx).Model(&models.Tag{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrTagNotFound
	}

	return r.GetTagByID(ctx, id)
}

// UpdateTag updates an existing tag's color/icon.
// Note: Name, Kind and ID are immutable and will not be updated.
func (r *Repository) UpdateTag(ctx context.Context, tag entities.Tag) (*entities.Tag, error) {
	updates := map[string]interface{}{
		"color": tag.Color,
		"icon":  tag.Icon,
	}

	result := r.db.DB.WithContext(ctx).Model(&models.Tag{}).Where("id = ?", tag.ID).Updates(updates)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrTagNotFound
	}

	return r.GetTagByID(ctx, tag.ID)
}

// DeleteTag removes a tag from the database by ID.
func (r *Repository) DeleteTag(ctx context.Context, id string) error {
	result := r.db.DB.WithContext(ctx).Where("id = ?", id).Delete(&models.Tag{})
	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected == 0 {
		return ErrTagNotFound
	}

	return nil
}

// DeleteTagByName removes the local (kind, name) row if one exists.
// Deleting a name with no local row - e.g. a tag only ever observed live
// on a worker - is not an error: the row's absence was already the
// correct managed state.
func (r *Repository) DeleteTagByName(ctx context.Context, kind entities.TagKind, name string) error {
	return r.db.DB.WithContext(ctx).
		Where("kind = ? AND name = ?", string(kind), name).
		Delete(&models.Tag{}).Error
}

// ReconcileMergedTags deletes the local "tag" rows for every source name
// after a rename/merge. It never touches the target's row: if target
// already had one, its color/icon wins; if not, the caller sets one
// explicitly via CreateTag/UpdateTag.
func (r *Repository) ReconcileMergedTags(ctx context.Context, sources []string) error {
	if len(sources) == 0 {
		return nil
	}

	return r.db.DB.WithContext(ctx).
		Where("kind = ? AND name IN ?", string(entities.TagKindTag), sources).
		Delete(&models.Tag{}).Error
}

// toTag converts a models.Tag to entities.Tag.
func toTag(model models.Tag) *entities.Tag {
	return &entities.Tag{
		ID:        model.ID,
		Name:      model.Name,
		Kind:      entities.TagKind(model.Kind),
		Color:     model.Color,
		Icon:      model.Icon,
		CreatedAt: model.CreatedAt,
		UpdatedAt: model.UpdatedAt,
	}
}
