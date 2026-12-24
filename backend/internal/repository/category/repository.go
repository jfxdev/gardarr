package category

import (
	"context"
	"errors"
	"strings"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"gorm.io/gorm"
)

type Repository struct {
	db *database.Database
}

func NewRepository(db *database.Database) *Repository {
	return &Repository{
		db: db,
	}
}

// CreateCategory inserts a new category into the database
func (r *Repository) CreateCategory(ctx context.Context, category entities.Category) (*entities.Category, error) {
	model := &models.Category{
		ID:                 category.ID,
		Name:               category.Name,
		DefaultTags:        models.StringArray(category.DefaultTags),
		DefaultDirectories: models.StringArray(category.DefaultDirectories),
		PreferredWorkerID:  category.PreferredWorkerID,
		MetadataSource:     category.MetadataSource,
		ReleaseType:        category.ReleaseType,
		Color:              category.Color,
		Icon:               category.Icon,
	}

	if err := r.db.DB.WithContext(ctx).Create(model).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, errors.New("category already exists")
		}

		return nil, err
	}

	return toCategory(*model), nil
}

// ListCategories retrieves all categories from the database
func (r *Repository) ListCategories(ctx context.Context) ([]*entities.Category, error) {
	var models []models.Category
	if err := r.db.DB.WithContext(ctx).Find(&models).Error; err != nil {
		return nil, err
	}

	result := make([]*entities.Category, len(models))
	for i, item := range models {
		result[i] = toCategory(item)
	}

	return result, nil
}

// GetCategoryByID retrieves a single category by its ID
func (r *Repository) GetCategoryByID(ctx context.Context, id string) (*entities.Category, error) {
	var model models.Category
	if err := r.db.DB.WithContext(ctx).Where("id = ?", id).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("category not found")
		}
		return nil, err
	}

	return toCategory(model), nil
}

// GetCategoryByName retrieves a single category by its name
func (r *Repository) GetCategoryByName(ctx context.Context, name string) (*entities.Category, error) {
	var model models.Category
	if err := r.db.DB.WithContext(ctx).Where("name = ?", name).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("category not found")
		}
		return nil, err
	}

	return toCategory(model), nil
}

// FindCategoryByName returns the category named name, or else the one whose
// name matches it ignoring case (Unicode-aware, which SQLite's LOWER is not),
// or nil when there is none. qBittorrent categories are free text, so "games"
// on a worker means the "Games" category.
func (r *Repository) FindCategoryByName(ctx context.Context, name string) (*entities.Category, error) {
	var exact []models.Category
	if err := r.db.DB.WithContext(ctx).Where("name = ?", name).Limit(1).Find(&exact).Error; err != nil {
		return nil, err
	}
	if len(exact) > 0 {
		return toCategory(exact[0]), nil
	}

	var all []models.Category
	if err := r.db.DB.WithContext(ctx).Order("name").Find(&all).Error; err != nil {
		return nil, err
	}
	for _, category := range all {
		if strings.EqualFold(category.Name, name) {
			return toCategory(category), nil
		}
	}
	return nil, nil
}

// UpdateCategory updates an existing category in the database
// Note: Name and ID are immutable and will not be updated
func (r *Repository) UpdateCategory(ctx context.Context, category entities.Category) (*entities.Category, error) {
	// Only update mutable fields
	updates := map[string]interface{}{
		"default_tags":        models.StringArray(category.DefaultTags),
		"default_directories": models.StringArray(category.DefaultDirectories),
		"preferred_worker_id": category.PreferredWorkerID,
		"metadata_source":     category.MetadataSource,
		"release_type":        category.ReleaseType,
		"color":               category.Color,
		"icon":                category.Icon,
	}

	if err := r.db.DB.WithContext(ctx).Model(&models.Category{}).Where("id = ?", category.ID).Updates(updates).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("category not found")
		}
		return nil, err
	}

	return r.GetCategoryByID(ctx, category.ID)
}

// PatchCategory writes only the fields set in patch, so a concurrent update of
// another field is never overwritten with a stale value.
func (r *Repository) PatchCategory(ctx context.Context, id string, patch entities.CategoryPatch) (*entities.Category, error) {
	updates := map[string]interface{}{}
	if patch.DefaultTags != nil {
		updates["default_tags"] = models.StringArray(patch.DefaultTags)
	}
	if patch.DefaultDirectories != nil {
		updates["default_directories"] = models.StringArray(patch.DefaultDirectories)
	}
	if patch.PreferredWorkerID != nil {
		updates["preferred_worker_id"] = *patch.PreferredWorkerID
	}
	if patch.MetadataSource != "" {
		updates["metadata_source"] = patch.MetadataSource
	}
	if patch.ReleaseType != "" {
		updates["release_type"] = patch.ReleaseType
	}
	if patch.Color != "" {
		updates["color"] = patch.Color
	}
	if patch.Icon != "" {
		updates["icon"] = patch.Icon
	}
	if len(updates) == 0 {
		return r.GetCategoryByID(ctx, id)
	}

	result := r.db.DB.WithContext(ctx).Model(&models.Category{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, errors.New("category not found")
	}

	return r.GetCategoryByID(ctx, id)
}

// DeleteCategory removes a category from the database by ID
func (r *Repository) DeleteCategory(ctx context.Context, id string) error {
	return r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The cleanup rule of the category goes with it: it has no meaning
		// without the category and would otherwise leak into the rule list.
		if err := tx.Where("category_id = ?", id).Delete(&models.CleanupRule{}).Error; err != nil {
			return err
		}
		result := tx.Where("id = ?", id).Delete(&models.Category{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("category not found")
		}
		return nil
	})
}

// toCategory converts a models.Category to entities.Category
func toCategory(model models.Category) *entities.Category {
	return &entities.Category{
		ID:                 model.ID,
		Name:               model.Name,
		DefaultTags:        []string(model.DefaultTags),
		DefaultDirectories: []string(model.DefaultDirectories),
		PreferredWorkerID:  model.PreferredWorkerID,
		MetadataSource:     model.MetadataSource,
		ReleaseType:        model.ReleaseType,
		Color:              model.Color,
		Icon:               model.Icon,
		CreatedAt:          model.CreatedAt,
		UpdatedAt:          model.UpdatedAt,
	}
}
