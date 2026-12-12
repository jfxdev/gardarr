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
)

var (
	ErrInvalidName       = errors.New("token name is required")
	ErrInvalidScope      = errors.New("scope must be 'read' or 'write'")
	ErrInvalidExpiration = errors.New("expiration must be a date between tomorrow and 365 days from today")
	ErrTooManyTokens     = errors.New("maximum number of active API tokens reached")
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

// IsAPIToken reports whether a raw credential looks like a Gardarr API token
func IsAPIToken(raw string) bool {
	return strings.HasPrefix(raw, TokenPrefix)
}

// Create issues a new token for the user and returns its plaintext value (shown only once).
// expiresOn is a YYYY-MM-DD date; the token stays valid until the end of that day
// in the application timezone.
func (s *Service) Create(ctx context.Context, userUUID uuid.UUID, name, scope, expiresOn string) (string, *entities.APIToken, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", nil, ErrInvalidName
	}
	if scope != entities.APITokenScopeRead && scope != entities.APITokenScopeWrite {
		return "", nil, ErrInvalidScope
	}

	expiresAt, err := s.resolveExpiration(ctx, expiresOn)
	if err != nil {
		return "", nil, err
	}

	active, err := s.repository.CountActiveUserTokens(ctx, userUUID, s.now())
	if err != nil {
		return "", nil, err
	}
	if active >= MaxActiveTokensPerUser {
		return "", nil, ErrTooManyTokens
	}

	plaintext, err := generateToken()
	if err != nil {
		return "", nil, err
	}

	token, err := s.repository.CreateToken(ctx, userUUID, name, plaintext[:displayPrefixLen], hashToken(plaintext), scope, expiresAt)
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

// resolveExpiration converts a YYYY-MM-DD date into the instant the token expires
// (start of the following day in the application timezone).
func (s *Service) resolveExpiration(ctx context.Context, expiresOn string) (time.Time, error) {
	loc := s.location(ctx)

	day, err := time.ParseInLocation(expiresOnLayout, strings.TrimSpace(expiresOn), loc)
	if err != nil {
		return time.Time{}, ErrInvalidExpiration
	}

	now := s.now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	if !day.After(today) || day.After(today.AddDate(0, 0, MaxLifetimeDays)) {
		return time.Time{}, ErrInvalidExpiration
	}

	return day.AddDate(0, 0, 1), nil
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
