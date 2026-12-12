package push

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrEndpointInUse = errors.New("push subscription belongs to another device or account")

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *database.Database) *Repository {
	return &Repository{db: db.DB}
}

func (r *Repository) Keys(ctx context.Context) (models.Settings, error) {
	var settings models.Settings
	err := r.db.WithContext(ctx).Select("vapid_public_key", "vapid_private_key").
		Where("id = ?", "system").Take(&settings).Error
	return settings, err
}

func (r *Repository) InitializeKeys(ctx context.Context, public, encryptedPrivate string) error {
	return r.db.WithContext(ctx).Model(&models.Settings{}).
		Where("id = ? AND COALESCE(vapid_public_key, '') = '' AND COALESCE(vapid_private_key, '') = ''", "system").
		Updates(map[string]any{"vapid_public_key": public, "vapid_private_key": encryptedPrivate}).Error
}

func (r *Repository) Devices(ctx context.Context, user uuid.UUID) ([]models.PushSubscription, []models.EventFilter, error) {
	var devices []models.PushSubscription
	var filters []models.EventFilter
	db := r.db.WithContext(ctx)
	scope := db.Model(&models.PushSubscription{}).Where("user_uuid = ?", user)
	if err := scope.Order("last_seen_at DESC").Find(&devices).Error; err != nil {
		return nil, nil, err
	}
	err := filterScope(db).Where("integration_id IN (?)", scope.Select("uuid")).Find(&filters).Error
	return devices, filters, err
}

func (r *Repository) FiltersForEvent(ctx context.Context, eventType string) ([]models.EventFilter, error) {
	var filters []models.EventFilter
	err := filterScope(r.db.WithContext(ctx)).Where("event_type_filter = ?", eventType).Find(&filters).Error
	return filters, err
}

func (r *Repository) Device(ctx context.Context, id uuid.UUID) (models.PushSubscription, error) {
	var device models.PushSubscription
	err := r.db.WithContext(ctx).Where("uuid = ?", id).Take(&device).Error
	return device, err
}

func (r *Repository) Register(ctx context.Context, device *models.PushSubscription, sessionID uuid.UUID, filters []models.EventFilter) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var session models.Session
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
			Where("id = ? AND user_uuid = ?", sessionID, device.UserUUID).Take(&session).Error; err != nil {
			return err
		}

		// Refresh an existing browser without changing its saved preferences.
		device.LastSeenAt = time.Now().UTC()
		result := tx.Model(&models.PushSubscription{}).
			Where("browser_id = ? AND user_uuid = ?", device.BrowserID, device.UserUUID).
			Updates(map[string]any{"endpoint_hash": device.EndpointHash, "credentials": device.Credentials,
				"locale": device.Locale, "last_seen_at": device.LastSeenAt})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected > 0 {
			return nil
		}

		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(device)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected != 0 {
			return replaceFilters(tx, device.UUID, filters)
		}

		var existing models.PushSubscription
		if err := tx.Where("endpoint_hash = ? AND user_uuid = ?", device.EndpointHash, device.UserUUID).
			Take(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrEndpointInUse
			}
			return err
		}
		device.BrowserID = existing.BrowserID
		return tx.Model(&existing).Updates(map[string]any{"credentials": device.Credentials,
			"locale": device.Locale, "last_seen_at": device.LastSeenAt}).Error
	})
}

func (r *Repository) Update(ctx context.Context, user, id uuid.UUID, updates map[string]any, filters []models.EventFilter) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var device models.PushSubscription
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("uuid").
			Where("uuid = ? AND user_uuid = ?", id, user).Take(&device).Error; err != nil {
			return err
		}
		if len(updates) != 0 {
			if err := tx.Model(&device).Updates(updates).Error; err != nil {
				return err
			}
		}
		if filters == nil {
			return nil
		}
		return replaceFilters(tx, id, filters)
	})
}

func (r *Repository) Delete(ctx context.Context, user, id uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return DeleteDevices(tx, "user_uuid = ? AND uuid = ?", user, id)
	})
}

func (r *Repository) DeleteExpired(ctx context.Context, device models.PushSubscription) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return DeleteDevices(tx, "uuid = ? AND credentials = ?", device.UUID, device.Credentials)
	})
}

// DeleteDevices runs inside the caller's transaction. Lock devices before
// removing filters so a concurrent settings edit cannot recreate orphan rows.
func DeleteDevices(tx *gorm.DB, query string, args ...any) error {
	var ids []uuid.UUID
	if err := tx.Model(&models.PushSubscription{}).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(query, args...).Pluck("uuid", &ids).Error; err != nil || len(ids) == 0 {
		return err
	}
	if err := filterScope(tx).Where("integration_id IN ?", ids).Delete(&models.EventFilter{}).Error; err != nil {
		return err
	}
	return tx.Where("uuid IN ?", ids).Delete(&models.PushSubscription{}).Error
}

func filterScope(db *gorm.DB) *gorm.DB {
	return db.Model(&models.EventFilter{}).Where("integration_type = ?", entities.EventFilterTypePush)
}

func replaceFilters(tx *gorm.DB, id uuid.UUID, filters []models.EventFilter) error {
	if err := filterScope(tx).Where("integration_id = ?", id).Delete(&models.EventFilter{}).Error; err != nil {
		return err
	}
	for i := range filters {
		filters[i].IntegrationID = id
		filters[i].IntegrationType = string(entities.EventFilterTypePush)
	}
	if len(filters) == 0 {
		return nil
	}
	return tx.Create(&filters).Error
}
