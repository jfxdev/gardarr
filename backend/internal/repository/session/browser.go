package session

import (
	"context"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/repository/push"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CreateBrowserSession replaces a different account's session and binds the
// browser to the new account in the same transaction as issuing the session.
func (r *Repository) CreateBrowserSession(ctx context.Context, session models.Session, browser uuid.UUID, previousToken string) (*entities.Session, bool, error) {
	displaced := false
	err := r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if previousToken != "" {
			// Use the same session-before-browser lock order as push registration.
			result := tx.Where("token = ? AND user_uuid <> ?", previousToken, session.UserUUID).Delete(&models.Session{})
			if result.Error != nil {
				return result.Error
			}
			displaced = result.RowsAffected > 0
		}
		if browser != uuid.Nil {
			if err := push.SwitchBrowserAccount(tx, browser, session.UserUUID); err != nil {
				return err
			}
		}
		return tx.Create(&session).Error
	})
	if err != nil {
		return nil, false, err
	}
	return toEntity(session), displaced, nil
}

func (r *Repository) LogoutBrowser(ctx context.Context, sessionID, user, browser uuid.UUID) error {
	return r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ?", sessionID).Delete(&models.Session{}).Error; err != nil {
			return err
		}
		if browser == uuid.Nil {
			return nil
		}
		if err := push.DeleteDevices(tx, "user_uuid = ? AND browser_id = ?", user, browser); err != nil {
			return err
		}
		// Logout clears the browser cookie, so its ownership row is unreachable.
		return tx.Where("uuid = ? AND user_uuid = ?", browser, user).Delete(&models.PushBrowser{}).Error
	})
}

func (r *Repository) LogoutAllBrowsers(ctx context.Context, user uuid.UUID) ([]string, error) {
	var tokens []string
	err := r.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Session{}).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_uuid = ?", user).Pluck("token", &tokens).Error; err != nil {
			return err
		}
		if err := tx.Where("user_uuid = ?", user).Delete(&models.Session{}).Error; err != nil {
			return err
		}
		if err := push.DeleteDevices(tx, "user_uuid = ?", user); err != nil {
			return err
		}
		return tx.Where("user_uuid = ?", user).Delete(&models.PushBrowser{}).Error
	})
	return tokens, err
}
