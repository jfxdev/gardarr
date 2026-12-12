package session

import (
	"bytes"
	"context"
	"errors"
	"slices"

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
		browsers := []uuid.UUID{}
		if browser != uuid.Nil {
			browsers = append(browsers, browser)
		}
		if previousToken != "" {
			// Use the same session-before-browser lock order as push registration.
			var previous models.Session
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
				Where("token = ? AND user_uuid <> ?", previousToken, session.UserUUID).Take(&previous).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err == nil {
				if err := tx.Delete(&previous).Error; err != nil {
					return err
				}
				displaced = true
				// A registration can commit before its response sets the
				// device cookie, so find the displaced session's browsers too.
				var registered []uuid.UUID
				if err := tx.Model(&models.PushSubscription{}).Where("session_id = ?", previous.ID).
					Pluck("browser_id", &registered).Error; err != nil {
					return err
				}
				browsers = append(browsers, registered...)
			}
		}
		slices.SortFunc(browsers, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		for _, id := range slices.Compact(browsers) {
			if err := push.SwitchBrowserAccount(tx, id, session.UserUUID); err != nil {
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
		if err := push.LockBrowsers(tx, "uuid = ? AND user_uuid = ?", browser, user); err != nil {
			return err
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
		if err := push.LockBrowsers(tx, "user_uuid = ?", user); err != nil {
			return err
		}
		if err := push.DeleteDevices(tx, "user_uuid = ?", user); err != nil {
			return err
		}
		return tx.Where("user_uuid = ?", user).Delete(&models.PushBrowser{}).Error
	})
	return tokens, err
}
