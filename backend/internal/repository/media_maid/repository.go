package media_maid

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Repository persists the single Media Maid configuration row.
type Repository struct{ db *database.Database }

func NewRepository(db *database.Database) *Repository { return &Repository{db: db} }

// Get returns the stored configuration, or a disabled empty one when nothing
// was saved yet.
func (r *Repository) Get(ctx context.Context) (*entities.MediaMaidConfig, error) {
	var row models.MediaMaidConfig
	err := r.db.DB.WithContext(ctx).Where("uuid = ?", models.MediaMaidConfigID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &entities.MediaMaidConfig{CategoryKinds: []entities.MediaMaidCategoryKind{}, PathMappings: []entities.MediaMaidPathMapping{}}, nil
	}
	if err != nil {
		return nil, err
	}
	return toEntity(row)
}

// Update runs mutate against the stored configuration and writes the columns
// it returns, all in one transaction that locks the row on Postgres (SQLite
// serializes writers: the seed insert below takes its write lock first). Reading,
// validating the merged result and writing under one boundary keeps two
// concurrent partial updates from combining into an invalid configuration.
// Only the returned columns are written, so fields the caller did not send are
// never overwritten. Keys are column names; use CategoryKindsJSON and
// PathMappingsJSON for the JSON columns. The row is created on first use.
func (r *Repository) Update(ctx context.Context, mutate func(current *entities.MediaMaidConfig) (map[string]any, error)) (*entities.MediaMaidConfig, error) {
	var result *entities.MediaMaidConfig
	err := r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seed := models.MediaMaidConfig{UUID: models.MediaMaidConfigID, CategoryKinds: "[]", PathMappings: "[]"}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
			return err
		}
		locked := tx
		if tx.Dialector.Name() == "postgres" {
			locked = tx.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		var row models.MediaMaidConfig
		if err := locked.Where("uuid = ?", models.MediaMaidConfigID).First(&row).Error; err != nil {
			return err
		}
		current, err := toEntity(row)
		if err != nil {
			return err
		}
		updates, err := mutate(current)
		if err != nil {
			return err
		}
		if len(updates) > 0 {
			if err := tx.Model(&models.MediaMaidConfig{}).Where("uuid = ?", models.MediaMaidConfigID).Updates(updates).Error; err != nil {
				return err
			}
			if err := tx.Where("uuid = ?", models.MediaMaidConfigID).First(&row).Error; err != nil {
				return err
			}
		}
		result, err = toEntity(row)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// CategoryKindsJSON encodes category mappings for Patch.
func CategoryKindsJSON(values []entities.MediaMaidCategoryKind) (string, error) {
	if values == nil {
		values = []entities.MediaMaidCategoryKind{}
	}
	raw, err := json.Marshal(values)
	return string(raw), err
}

// PathMappingsJSON encodes path mappings for Patch.
func PathMappingsJSON(values []entities.MediaMaidPathMapping) (string, error) {
	if values == nil {
		values = []entities.MediaMaidPathMapping{}
	}
	raw, err := json.Marshal(values)
	return string(raw), err
}

func toEntity(row models.MediaMaidConfig) (*entities.MediaMaidConfig, error) {
	out := &entities.MediaMaidConfig{
		Enabled:        row.Enabled,
		URL:            row.URL,
		EncryptedToken: row.EncryptedToken,
		CategoryKinds:  []entities.MediaMaidCategoryKind{},
		PathMappings:   []entities.MediaMaidPathMapping{},
		UpdatedAt:      row.UpdatedAt,
	}
	if row.CategoryKinds != "" {
		if err := json.Unmarshal([]byte(row.CategoryKinds), &out.CategoryKinds); err != nil {
			return nil, err
		}
	}
	if row.PathMappings != "" {
		if err := json.Unmarshal([]byte(row.PathMappings), &out.PathMappings); err != nil {
			return nil, err
		}
	}
	return out, nil
}
