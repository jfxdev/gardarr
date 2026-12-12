package apitoken

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	repository "github.com/jfxdev/gardarr/internal/repository/api_token"
	"github.com/jfxdev/gardarr/internal/services/settings"
)

const (
	// TokenPrefix identifies Gardarr API tokens in the Authorization header
	TokenPrefix = "gdr_"
	// MaxLifetimeDays is the longest an API token may live
	MaxLifetimeDays = 365
	// MaxActiveTokensPerUser caps how many usable tokens a single user can hold
	MaxActiveTokensPerUser = 25

	tokenRandomBytes   = 32
	displayPrefixLen   = 12
	lastUsedResolution = time.Minute
	expiresOnLayout    = "2006-01-02"
	maxNameLength      = 100
)

var (
	ErrInvalidName       = errors.New("token name is required")
	ErrInvalidScope      = errors.New("scope must be 'read' or 'write'")
	ErrInvalidExpiration = errors.New("expiration must be a date between tomorrow and 365 days from today")
	ErrTooManyTokens     = repository.ErrTokenLimitReached
	ErrInvalidToken      = errors.New("invalid API token")
	ErrExpiredToken      = errors.New("API token expired")
	ErrRevokedToken      = errors.New("API token revoked")
	ErrTokenNotFound     = repository.ErrTokenNotFound
)

// Service handles API token business logic
type Service struct {
	repository *repository.Repository
	settings   *settings.Service
	now        func() time.Time
}

// NewService creates a new API token service
func NewService(db *database.Database) *Service {
	return &Service{
		repository: repository.NewRepository(db),
		settings:   settings.NewService(db),
		now:        time.Now,
	}
}

// IsCredentialError reports whether err means the presented token is not
// usable (unknown, expired or revoked), as opposed to a storage failure.
func IsCredentialError(err error) bool {
	return errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrExpiredToken) || errors.Is(err, ErrRevokedToken)
}

// IsAPIToken reports whether a raw credential looks like a Gardarr API token
func IsAPIToken(raw string) bool {
	return strings.HasPrefix(raw, TokenPrefix)
}

// Create issues a new token for the user and returns its plaintext value (shown only once).
// expiresOn is a YYYY-MM-DD date; the token stays valid until the end of that day
// in the application timezone.
func (s *Service) Create(ctx context.Context, userUUID uuid.UUID, name, scope, expiresOn string) (string, *entities.APIToken, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxNameLength {
		return "", nil, ErrInvalidName
	}
	if scope != entities.APITokenScopeRead && scope != entities.APITokenScopeWrite {
		return "", nil, ErrInvalidScope
	}

	expiresAt, err := s.resolveExpiration(ctx, expiresOn)
	if err != nil {
		return "", nil, err
	}

	plaintext, err := generateToken()
	if err != nil {
		return "", nil, err
	}

	token, err := s.repository.CreateTokenWithinLimit(ctx, userUUID, name, plaintext[:displayPrefixLen], hashToken(plaintext), scope, expiresAt, s.now(), MaxActiveTokensPerUser)
	if err != nil {
		return "", nil, err
	}

	return plaintext, token, nil
}

// ListByUser returns the user's non-revoked tokens
func (s *Service) ListByUser(ctx context.Context, userUUID uuid.UUID) ([]*entities.APIToken, error) {
	return s.repository.ListUserTokens(ctx, userUUID)
}

// ListAll returns every non-revoked token with its owner (admin view)
func (s *Service) ListAll(ctx context.Context) ([]*entities.APIToken, error) {
	return s.repository.ListAllTokens(ctx)
}

// Revoke revokes one of the user's own tokens
func (s *Service) Revoke(ctx context.Context, userUUID, tokenUUID uuid.UUID) error {
	return s.repository.RevokeToken(ctx, tokenUUID, &userUUID, s.now())
}

// RevokeAny revokes any user's token (admin)
func (s *Service) RevokeAny(ctx context.Context, tokenUUID uuid.UUID) error {
	return s.repository.RevokeToken(ctx, tokenUUID, nil, s.now())
}

// Validate authenticates a raw token. The returned user carries the owner's
// current role, so role changes apply to existing tokens immediately.
func (s *Service) Validate(ctx context.Context, raw, clientIP string) (*entities.User, *entities.APIToken, error) {
	if !IsAPIToken(raw) {
		return nil, nil, ErrInvalidToken
	}

	token, err := s.repository.GetTokenByHash(ctx, hashToken(raw))
	if err != nil {
		if errors.Is(err, repository.ErrTokenNotFound) {
			return nil, nil, ErrInvalidToken
		}
		return nil, nil, err
	}

	now := s.now()
	if token.IsRevoked() {
		return nil, nil, ErrRevokedToken
	}
	if !now.Before(token.ExpiresAt) {
		return nil, nil, ErrExpiredToken
	}
	if token.Owner == nil {
		return nil, nil, ErrInvalidToken
	}

	if token.LastUsedAt == nil || now.Sub(*token.LastUsedAt) >= lastUsedResolution || token.LastUsedIP != clientIP {
		if err := s.repository.TouchLastUsed(ctx, token.UUID, now, clientIP); err == nil {
			token.LastUsedAt = &now
			token.LastUsedIP = clientIP
		}
	}

	return token.Owner, token, nil
}

// ExpirationBounds returns the first and last dates (YYYY-MM-DD) a new token may
// expire on, computed in the application timezone. Clients use them so a
// browser in another timezone never proposes a date the server rejects.
func (s *Service) ExpirationBounds(ctx context.Context) (minDate, maxDate string) {
	today := s.today(ctx)
	return today.AddDate(0, 0, 1).Format(expiresOnLayout), today.AddDate(0, 0, MaxLifetimeDays).Format(expiresOnLayout)
}

// resolveExpiration converts a YYYY-MM-DD date into the instant the token expires
// (start of the following day in the application timezone), expressed in UTC.
func (s *Service) resolveExpiration(ctx context.Context, expiresOn string) (time.Time, error) {
	today := s.today(ctx)

	day, err := time.ParseInLocation(expiresOnLayout, strings.TrimSpace(expiresOn), today.Location())
	if err != nil {
		return time.Time{}, ErrInvalidExpiration
	}

	if !day.After(today) || day.After(today.AddDate(0, 0, MaxLifetimeDays)) {
		return time.Time{}, ErrInvalidExpiration
	}

	return day.AddDate(0, 0, 1).UTC(), nil
}

// today returns midnight of the current day in the application timezone
func (s *Service) today(ctx context.Context) time.Time {
	loc := s.location(ctx)
	now := s.now().In(loc)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
}

func (s *Service) location(ctx context.Context) *time.Location {
	if s.settings == nil {
		return time.UTC
	}
	timezone, err := s.settings.GetTimezone(ctx)
	if err != nil || timezone == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

func generateToken() (string, error) {
	b := make([]byte, tokenRandomBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
