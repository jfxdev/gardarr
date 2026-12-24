package tracker

import (
	"context"
	"errors"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const settingsID = "system"

// Repository stores the tracker automation settings and the failing hosts.
type Repository struct {
	db *database.Database
}

func NewRepository(db *database.Database) *Repository {
	return &Repository{db: db}
}

// GetSettings returns the stored settings, or the defaults when none were
// saved yet.
func (r *Repository) GetSettings(ctx context.Context, defaults entities.TrackerSettings) (entities.TrackerSettings, error) {
	var row models.TrackerSettings
	err := r.db.DB.WithContext(ctx).Where("id = ?", settingsID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return defaults, nil
	}
	if err != nil {
		return entities.TrackerSettings{}, err
	}
	return toSettings(row), nil
}

// PatchSettings changes only the given columns (list_url, auto_reinforce,
// auto_stalled_hours, dead_after_days) and returns the settings afterwards, so
// a concurrent edit of another field is not reverted. The row is created from
// defaults first when none exists.
func (r *Repository) PatchSettings(ctx context.Context, defaults entities.TrackerSettings, updates map[string]any) (entities.TrackerSettings, error) {
	var out entities.TrackerSettings
	err := r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seed := models.TrackerSettings{
			ID:               settingsID,
			ListURL:          defaults.ListURL,
			AutoReinforce:    defaults.AutoReinforce,
			AutoStalledHours: defaults.AutoStalledHours,
			DeadAfterDays:    defaults.DeadAfterDays,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
			return err
		}
		if len(updates) > 0 {
			if err := tx.Model(&models.TrackerSettings{}).Where("id = ?", settingsID).Updates(updates).Error; err != nil {
				return err
			}
		}
		var row models.TrackerSettings
		if err := tx.Where("id = ?", settingsID).First(&row).Error; err != nil {
			return err
		}
		out = toSettings(row)
		return nil
	})
	return out, err
}

// ListFailures returns every host recorded as failing.
func (r *Repository) ListFailures(ctx context.Context) ([]entities.TrackerHostFailure, error) {
	var rows []models.TrackerHostFailure
	if err := r.db.DB.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]entities.TrackerHostFailure, len(rows))
	for i, row := range rows {
		result[i] = entities.TrackerHostFailure{Host: row.Host, FailingSince: row.FailingSince, LastSeenAt: row.LastSeenAt}
	}
	return result, nil
}

// SyncFailures records the hosts that fail now and forgets the ones that
// recovered, in one transaction. A host that already fails keeps its original
// failing_since. Hosts in recovered are removed; when complete is true every
// host that is neither failing nor recovered is removed too, because the scan
// saw no torrent using it any more. Times are stored in UTC.
func (r *Repository) SyncFailures(ctx context.Context, now time.Time, failing, recovered []string, complete bool) error {
	now = now.UTC()
	return r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, host := range failing {
			row := models.TrackerHostFailure{Host: host, FailingSince: now, LastSeenAt: now}
			err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "host"}},
				DoUpdates: clause.AssignmentColumns([]string{"last_seen_at"}),
			}).Create(&row).Error
			if err != nil {
				return err
			}
		}
		if len(recovered) > 0 {
			if err := tx.Where("host IN ?", recovered).Delete(&models.TrackerHostFailure{}).Error; err != nil {
				return err
			}
		}
		if complete {
			query := tx.Where("1 = 1")
			if len(failing) > 0 {
				query = tx.Where("host NOT IN ?", failing)
			}
			return query.Delete(&models.TrackerHostFailure{}).Error
		}
		return nil
	})
}

func toSettings(row models.TrackerSettings) entities.TrackerSettings {
	return entities.TrackerSettings{
		ListURL:          row.ListURL,
		AutoReinforce:    row.AutoReinforce,
		AutoStalledHours: row.AutoStalledHours,
		DeadAfterDays:    row.DeadAfterDays,
		UpdatedAt:        row.UpdatedAt,
	}
}
