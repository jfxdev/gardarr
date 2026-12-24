// Package cleanup stores share goals, the disk guard of each worker and the
// options they share.
package cleanup

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrNotFound is returned when the rule or guard does not exist
var ErrNotFound = errors.New("cleanup record not found")

type Repository struct {
	db *database.Database
}

func NewRepository(db *database.Database) *Repository {
	return &Repository{db: db}
}

// lockForUpdate locks the row being read on Postgres. SQLite serializes
// writers on its single connection.
func lockForUpdate(tx *gorm.DB) *gorm.DB {
	if tx.Dialector.Name() == "postgres" {
		return tx.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return tx
}

// GetSettings returns the stored settings, or nil when none were saved
func (r *Repository) GetSettings(ctx context.Context) (*models.CleanupSettings, error) {
	var rows []models.CleanupSettings
	if err := r.db.DB.WithContext(ctx).Where("id = ?", models.CleanupSettingsID).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// SaveProtectTags stores the protection tags, creating the settings row on first use
func (r *Repository) SaveProtectTags(ctx context.Context, tags []string) error {
	return r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []models.CleanupSettings
		if err := lockForUpdate(tx).Where("id = ?", models.CleanupSettingsID).Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return tx.Create(&models.CleanupSettings{ID: models.CleanupSettingsID, ProtectTags: tags}).Error
		}
		return tx.Model(&models.CleanupSettings{}).Where("id = ?", models.CleanupSettingsID).Update("protect_tags", models.StringArray(tags)).Error
	})
}

func (r *Repository) ListRules(ctx context.Context) ([]models.CleanupRule, error) {
	var rows []models.CleanupRule
	if err := r.db.DB.WithContext(ctx).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *Repository) GetRule(ctx context.Context, categoryID string) (*models.CleanupRule, error) {
	var rows []models.CleanupRule
	if err := r.db.DB.WithContext(ctx).Where("category_id = ?", categoryID).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// MutateRule reads the rule of a scope (a blank rule when none exists yet),
// lets mutate change and validate it, and writes it back in one transaction,
// so two edits of different fields cannot overwrite each other.
func (r *Repository) MutateRule(ctx context.Context, categoryID string, mutate func(rule *models.CleanupRule) error) (*models.CleanupRule, error) {
	var result models.CleanupRule
	err := r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []models.CleanupRule
		if err := lockForUpdate(tx).Where("category_id = ?", categoryID).Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		exists := len(rows) > 0
		row := models.CleanupRule{UUID: uuid.New(), CategoryID: categoryID}
		if exists {
			row = rows[0]
		}
		if err := mutate(&row); err != nil {
			return err
		}
		row.UpdatedAt = time.Now().UTC()
		if exists {
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
		} else if err := tx.Create(&row).Error; err != nil {
			return err
		}
		result = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (r *Repository) DeleteRule(ctx context.Context, categoryID string) error {
	res := r.db.DB.WithContext(ctx).Where("category_id = ?", categoryID).Delete(&models.CleanupRule{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) ListGuards(ctx context.Context) ([]models.CleanupDiskGuard, error) {
	var rows []models.CleanupDiskGuard
	if err := r.db.DB.WithContext(ctx).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *Repository) GetGuard(ctx context.Context, workerID uuid.UUID) (*models.CleanupDiskGuard, error) {
	var rows []models.CleanupDiskGuard
	if err := r.db.DB.WithContext(ctx).Where("worker_uuid = ?", workerID).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// MutateGuard is MutateRule for the disk guard of one worker. The worker must exist.
func (r *Repository) MutateGuard(ctx context.Context, workerID uuid.UUID, mutate func(guard *models.CleanupDiskGuard) error) (*models.CleanupDiskGuard, error) {
	var result models.CleanupDiskGuard
	err := r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []models.CleanupDiskGuard
		if err := lockForUpdate(tx).Where("worker_uuid = ?", workerID).Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		exists := len(rows) > 0
		row := models.CleanupDiskGuard{UUID: uuid.New(), WorkerUUID: workerID}
		if exists {
			row = rows[0]
		}
		if err := mutate(&row); err != nil {
			return err
		}
		row.UpdatedAt = time.Now().UTC()
		if exists {
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
		} else if err := tx.Create(&row).Error; err != nil {
			return err
		}
		result = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// SaveGuardState stores only what the engine owns (engaged flag and the
// torrents it paused), so a concurrent edit of the thresholds survives.
func (r *Repository) SaveGuardState(ctx context.Context, workerID uuid.UUID, engaged bool, engagedAt *time.Time, paused []string) error {
	return r.db.DB.WithContext(ctx).Model(&models.CleanupDiskGuard{}).Where("worker_uuid = ?", workerID).Updates(map[string]interface{}{
		"engaged":       engaged,
		"engaged_at":    engagedAt,
		"paused_hashes": models.StringArray(paused),
	}).Error
}

func (r *Repository) DeleteGuard(ctx context.Context, workerID uuid.UUID) error {
	res := r.db.DB.WithContext(ctx).Where("worker_uuid = ?", workerID).Delete(&models.CleanupDiskGuard{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// GetIssueSettings returns the stored detector settings, or nil when none were saved
func (r *Repository) GetIssueSettings(ctx context.Context) (*models.TorrentIssueSettings, error) {
	var rows []models.TorrentIssueSettings
	if err := r.db.DB.WithContext(ctx).Where("id = ?", models.TorrentIssueSettingsID).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// MutateIssueSettings reads the settings row (starting from defaults when none
// exists yet), lets mutate change and validate it, and writes it back in one
// transaction, so two edits of different fields cannot overwrite each other.
func (r *Repository) MutateIssueSettings(ctx context.Context, defaults models.TorrentIssueSettings, mutate func(row *models.TorrentIssueSettings) error) (*models.TorrentIssueSettings, error) {
	var result models.TorrentIssueSettings
	err := r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []models.TorrentIssueSettings
		if err := lockForUpdate(tx).Where("id = ?", models.TorrentIssueSettingsID).Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		exists := len(rows) > 0
		row := defaults
		row.ID = models.TorrentIssueSettingsID
		if exists {
			row = rows[0]
		}
		if err := mutate(&row); err != nil {
			return err
		}
		row.UpdatedAt = time.Now().UTC()
		if exists {
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
		} else if err := tx.Create(&row).Error; err != nil {
			return err
		}
		result = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// ListIssues returns the observed issues, confirmed or not, oldest first
func (r *Repository) ListIssues(ctx context.Context) ([]models.TorrentIssue, error) {
	var rows []models.TorrentIssue
	if err := r.db.DB.WithContext(ctx).Order("since ASC").Order("hash ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ReplaceWorkerIssues makes rows the complete set of issues of one worker. A
// row that already exists keeps its UUID and creation time.
func (r *Repository) ReplaceWorkerIssues(ctx context.Context, workerID uuid.UUID, rows []models.TorrentIssue) error {
	return r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("worker_uuid = ?", workerID).Delete(&models.TorrentIssue{}).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for i := range rows {
			rows[i].WorkerUUID = workerID
			rows[i].UpdatedAt = time.Now().UTC()
		}
		return tx.CreateInBatches(&rows, 100).Error
	})
}
