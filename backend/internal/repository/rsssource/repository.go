// Package rsssource persists external RSS sources, their per-feed rules and
// the record of every item processed from them.
package rsssource

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrNotFound     = errors.New("rss source not found")
	ErrRuleNotFound = errors.New("rss source rule not found")
	ErrRuleExists   = errors.New("a rule for this feed already exists")
)

const (
	uuidCondition       = "uuid = ?"
	sourceUUIDCondition = "source_uuid = ?"
)

// retryableGrabStatuses are outcomes an explicit (push) grab may retry, for
// example after the missing rule was created.
var retryableGrabStatuses = []string{entities.RSSGrabStatusNoRule, entities.RSSGrabStatusNoMagnet, entities.RSSGrabStatusFailed}

// grabStatusProcessing marks a claimed item while its grab runs.
const grabStatusProcessing = "processing"

type Repository struct{ db *database.Database }

func NewRepository(db *database.Database) *Repository { return &Repository{db: db} }

func (r *Repository) Create(ctx context.Context, source entities.RSSSource) (*entities.RSSSource, error) {
	row := sourceModel(source)
	if err := r.db.DB.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	return r.Get(ctx, row.UUID)
}

func (r *Repository) List(ctx context.Context, enabledOnly bool) ([]*entities.RSSSource, error) {
	var rows []models.RSSSource
	query := r.db.DB.WithContext(ctx).Order("created_at DESC")
	if enabledOnly {
		query = query.Where("enabled = ?", true)
	}
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*entities.RSSSource, 0, len(rows))
	for _, row := range rows {
		out = append(out, sourceEntity(row))
	}
	return out, nil
}

func (r *Repository) Get(ctx context.Context, id uuid.UUID) (*entities.RSSSource, error) {
	var row models.RSSSource
	err := r.db.DB.WithContext(ctx).Where(uuidCondition, id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return sourceEntity(row), nil
}

// Patch updates only the given columns, so concurrent edits of other fields
// are kept.
func (r *Repository) Patch(ctx context.Context, id uuid.UUID, updates map[string]interface{}) (*entities.RSSSource, error) {
	if len(updates) > 0 {
		result := r.db.DB.WithContext(ctx).Model(&models.RSSSource{}).Where(uuidCondition, id).Updates(updates)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected == 0 {
			return nil, ErrNotFound
		}
	}
	return r.Get(ctx, id)
}

// SetPollResult stores when a source was last polled and its last error.
func (r *Repository) SetPollResult(ctx context.Context, id uuid.UUID, at time.Time, pollErr string) error {
	return r.db.DB.WithContext(ctx).Model(&models.RSSSource{}).Where(uuidCondition, id).
		Updates(map[string]interface{}{"last_polled_at": at.UTC(), "last_error": pollErr}).Error
}

// Delete removes a source with its grabs and rules, dependents first, in one
// transaction (foreign keys are enforced in production).
func (r *Repository) Delete(ctx context.Context, id uuid.UUID) error {
	return r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where(sourceUUIDCondition, id).Delete(&models.RSSSourceGrab{}).Error; err != nil {
			return err
		}
		if err := tx.Where(sourceUUIDCondition, id).Delete(&models.RSSSourceRule{}).Error; err != nil {
			return err
		}
		result := tx.Where(uuidCondition, id).Delete(&models.RSSSource{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (r *Repository) CreateRule(ctx context.Context, rule entities.RSSSourceRule) (*entities.RSSSourceRule, error) {
	row, err := ruleModel(rule)
	if err != nil {
		return nil, err
	}
	result := r.db.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrRuleExists
	}
	return r.GetRule(ctx, rule.SourceUUID, row.UUID)
}

func (r *Repository) ListRules(ctx context.Context, sourceID uuid.UUID) ([]*entities.RSSSourceRule, error) {
	var rows []models.RSSSourceRule
	if err := r.db.DB.WithContext(ctx).Where(sourceUUIDCondition, sourceID).Order("feed_title ASC, feed_id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*entities.RSSSourceRule, 0, len(rows))
	for _, row := range rows {
		out = append(out, ruleEntity(row))
	}
	return out, nil
}

func (r *Repository) GetRule(ctx context.Context, sourceID, ruleID uuid.UUID) (*entities.RSSSourceRule, error) {
	var row models.RSSSourceRule
	err := r.db.DB.WithContext(ctx).Where("source_uuid = ? AND uuid = ?", sourceID, ruleID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRuleNotFound
	}
	if err != nil {
		return nil, err
	}
	return ruleEntity(row), nil
}

// FindEnabledRule returns the enabled rule for a feed, or ErrRuleNotFound.
func (r *Repository) FindEnabledRule(ctx context.Context, sourceID uuid.UUID, feedID string) (*entities.RSSSourceRule, error) {
	var row models.RSSSourceRule
	err := r.db.DB.WithContext(ctx).Where("source_uuid = ? AND feed_id = ? AND enabled = ?", sourceID, feedID, true).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRuleNotFound
	}
	if err != nil {
		return nil, err
	}
	return ruleEntity(row), nil
}

// PatchRule updates only the given columns. A "tags" value must be a
// []string; it is stored as JSON.
func (r *Repository) PatchRule(ctx context.Context, sourceID, ruleID uuid.UUID, updates map[string]interface{}) (*entities.RSSSourceRule, error) {
	if tags, ok := updates["tags"].([]string); ok {
		encoded, err := encodeTags(tags)
		if err != nil {
			return nil, err
		}
		updates["tags"] = encoded
	}
	if len(updates) > 0 {
		result := r.db.DB.WithContext(ctx).Model(&models.RSSSourceRule{}).Where("source_uuid = ? AND uuid = ?", sourceID, ruleID).Updates(updates)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected == 0 {
			return nil, ErrRuleNotFound
		}
	}
	return r.GetRule(ctx, sourceID, ruleID)
}

func (r *Repository) DeleteRule(ctx context.Context, sourceID, ruleID uuid.UUID) error {
	result := r.db.DB.WithContext(ctx).Where("source_uuid = ? AND uuid = ?", sourceID, ruleID).Delete(&models.RSSSourceRule{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrRuleNotFound
	}
	return nil
}

// ClaimGrab atomically reserves an item for processing. It returns false when
// the item was already processed; with retry, an item whose earlier attempt
// ended in a retryable status is claimed again.
func (r *Repository) ClaimGrab(ctx context.Context, sourceID uuid.UUID, itemID, trigger string, retry bool) (bool, error) {
	row := models.RSSSourceGrab{SourceUUID: sourceID, ItemID: itemID, Status: grabStatusProcessing, Trigger: trigger, CreatedAt: time.Now().UTC()}
	result := r.db.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 1 {
		return true, nil
	}
	if !retry {
		return false, nil
	}
	result = r.db.DB.WithContext(ctx).Model(&models.RSSSourceGrab{}).
		Where("source_uuid = ? AND item_id = ? AND status IN ?", sourceID, itemID, retryableGrabStatuses).
		Updates(map[string]interface{}{"status": grabStatusProcessing, "error": "", "trigger": trigger, "created_at": time.Now().UTC()})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

// FinishGrab stores the outcome of a claimed item.
func (r *Repository) FinishGrab(ctx context.Context, grab entities.RSSSourceGrab) (*entities.RSSSourceGrab, error) {
	updates := map[string]interface{}{
		"feed_id":     grab.FeedID,
		"title":       grab.Title,
		"magnet_uri":  grab.MagnetURI,
		"worker_uuid": grab.WorkerUUID,
		"status":      grab.Status,
		"error":       grab.Error,
	}
	if err := r.db.DB.WithContext(ctx).Model(&models.RSSSourceGrab{}).
		Where("source_uuid = ? AND item_id = ?", grab.SourceUUID, grab.ItemID).Updates(updates).Error; err != nil {
		return nil, err
	}
	return r.GetGrab(ctx, grab.SourceUUID, grab.ItemID)
}

func (r *Repository) GetGrab(ctx context.Context, sourceID uuid.UUID, itemID string) (*entities.RSSSourceGrab, error) {
	var row models.RSSSourceGrab
	err := r.db.DB.WithContext(ctx).Where("source_uuid = ? AND item_id = ?", sourceID, itemID).First(&row).Error
	if err != nil {
		return nil, err
	}
	return grabEntity(row), nil
}

// KnownItemIDs returns which of itemIDs already have a grab record.
func (r *Repository) KnownItemIDs(ctx context.Context, sourceID uuid.UUID, itemIDs []string) (map[string]bool, error) {
	known := make(map[string]bool, len(itemIDs))
	if len(itemIDs) == 0 {
		return known, nil
	}
	var ids []string
	if err := r.db.DB.WithContext(ctx).Model(&models.RSSSourceGrab{}).
		Where("source_uuid = ? AND item_id IN ?", sourceID, itemIDs).Pluck("item_id", &ids).Error; err != nil {
		return nil, err
	}
	for _, id := range ids {
		known[id] = true
	}
	return known, nil
}

func (r *Repository) ListGrabs(ctx context.Context, sourceID uuid.UUID, limit, offset int) ([]*entities.RSSSourceGrab, int64, error) {
	var rows []models.RSSSourceGrab
	var total int64
	query := r.db.DB.WithContext(ctx).Model(&models.RSSSourceGrab{}).Where(sourceUUIDCondition, sourceID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("created_at DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]*entities.RSSSourceGrab, 0, len(rows))
	for _, row := range rows {
		out = append(out, grabEntity(row))
	}
	return out, total, nil
}

func sourceModel(value entities.RSSSource) models.RSSSource {
	return models.RSSSource{
		UUID: value.UUID, Name: value.Name, Kind: value.Kind, BaseURL: value.BaseURL, Username: value.Username,
		EncryptedSecret: value.EncryptedSecret, Trigger: value.Trigger, PollIntervalSeconds: value.PollIntervalSeconds,
		Enabled: value.Enabled,
	}
}

func sourceEntity(row models.RSSSource) *entities.RSSSource {
	return &entities.RSSSource{
		UUID: row.UUID, Name: row.Name, Kind: row.Kind, BaseURL: row.BaseURL, Username: row.Username,
		EncryptedSecret: row.EncryptedSecret, Trigger: row.Trigger, PollIntervalSeconds: row.PollIntervalSeconds,
		Enabled: row.Enabled, LastPolledAt: row.LastPolledAt, LastError: row.LastError,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func ruleModel(value entities.RSSSourceRule) (models.RSSSourceRule, error) {
	tags, err := encodeTags(value.Tags)
	if err != nil {
		return models.RSSSourceRule{}, err
	}
	return models.RSSSourceRule{
		UUID: value.UUID, SourceUUID: value.SourceUUID, FeedID: value.FeedID, FeedTitle: value.FeedTitle,
		WorkerUUID: value.WorkerUUID, Category: value.Category, Tags: tags, Enabled: value.Enabled,
	}, nil
}

func ruleEntity(row models.RSSSourceRule) *entities.RSSSourceRule {
	var tags []string
	if row.Tags != "" {
		if err := json.Unmarshal([]byte(row.Tags), &tags); err != nil {
			tags = nil
		}
	}
	if tags == nil {
		tags = []string{}
	}
	return &entities.RSSSourceRule{
		UUID: row.UUID, SourceUUID: row.SourceUUID, FeedID: row.FeedID, FeedTitle: row.FeedTitle,
		WorkerUUID: row.WorkerUUID, Category: row.Category, Tags: tags, Enabled: row.Enabled,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func grabEntity(row models.RSSSourceGrab) *entities.RSSSourceGrab {
	return &entities.RSSSourceGrab{
		UUID: row.UUID, SourceUUID: row.SourceUUID, ItemID: row.ItemID, FeedID: row.FeedID, Title: row.Title,
		MagnetURI: row.MagnetURI, WorkerUUID: row.WorkerUUID, Status: row.Status, Error: row.Error,
		Trigger: row.Trigger, CreatedAt: row.CreatedAt,
	}
}

func encodeTags(tags []string) (string, error) {
	if tags == nil {
		tags = []string{}
	}
	encoded, err := json.Marshal(tags)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}
