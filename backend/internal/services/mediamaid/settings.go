package mediamaid

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/jfxdev/gardarr/internal/entities"
	mediamaidrepo "github.com/jfxdev/gardarr/internal/repository/media_maid"
)

const (
	maxCategoryLength = 100
	maxPathLength     = 500
	maxMappings       = 100
)

// ErrNotConfigured means the integration has no URL or token to talk to.
var ErrNotConfigured = errors.New("Media Maid URL and API token are not configured")

// validationError marks a caller mistake, so handlers answer 422 instead of 500.
type validationError struct{ message string }

func (e *validationError) Error() string { return e.message }

func invalid(format string, args ...any) error {
	return &validationError{message: fmt.Sprintf(format, args...)}
}

// IsValidationError reports whether err is a rejected input rather than a
// storage or encryption failure.
func IsValidationError(err error) bool {
	var target *validationError
	return errors.As(err, &target) || errors.Is(err, ErrNotConfigured)
}

// UpdateInput carries only the fields a caller sent. A nil pointer keeps the
// stored value; an empty Token keeps the stored token.
type UpdateInput struct {
	Enabled       *bool
	URL           *string
	Token         *string
	CategoryKinds *[]entities.MediaMaidCategoryKind
	PathMappings  *[]entities.MediaMaidPathMapping
}

// Settings returns the stored configuration (never the token in clear).
func (s *Service) Settings(ctx context.Context) (*entities.MediaMaidConfig, error) {
	return s.repo.Get(ctx)
}

// UpdateSettings validates every field before the first write, so an invalid
// field never leaves the configuration half updated. The merge with the stored
// values is validated inside the repository transaction, so concurrent partial
// updates cannot combine into an enabled integration without a URL or token.
func (s *Service) UpdateSettings(ctx context.Context, input UpdateInput) (*entities.MediaMaidConfig, error) {
	return s.repo.Update(ctx, func(current *entities.MediaMaidConfig) (map[string]any, error) {
		return s.plan(current, input)
	})
}

// plan returns the columns to write for input applied on top of current.
func (s *Service) plan(current *entities.MediaMaidConfig, input UpdateInput) (map[string]any, error) {
	updates := map[string]any{}
	merged := *current

	if input.URL != nil {
		normalized, err := normalizeURL(*input.URL)
		if err != nil {
			return nil, err
		}
		merged.URL = normalized
		updates["url"] = normalized
	}
	if input.Token != nil {
		if token := strings.TrimSpace(*input.Token); token != "" {
			if hasControl(token) || len(token) > 512 {
				return nil, invalid("invalid Media Maid API token")
			}
			encrypted, err := s.crypto.Encrypt(token)
			if err != nil {
				return nil, err
			}
			merged.EncryptedToken = encrypted
			updates["encrypted_token"] = encrypted
		}
	}
	if input.CategoryKinds != nil {
		cleaned, err := cleanCategoryKinds(*input.CategoryKinds)
		if err != nil {
			return nil, err
		}
		raw, err := mediamaidrepo.CategoryKindsJSON(cleaned)
		if err != nil {
			return nil, err
		}
		merged.CategoryKinds = cleaned
		updates["category_kinds"] = raw
	}
	if input.PathMappings != nil {
		cleaned, err := cleanPathMappings(*input.PathMappings)
		if err != nil {
			return nil, err
		}
		raw, err := mediamaidrepo.PathMappingsJSON(cleaned)
		if err != nil {
			return nil, err
		}
		merged.PathMappings = cleaned
		updates["path_mappings"] = raw
	}
	if input.Enabled != nil {
		merged.Enabled = *input.Enabled
		updates["enabled"] = *input.Enabled
	}
	if merged.Enabled && (merged.URL == "" || merged.EncryptedToken == "") {
		return nil, ErrNotConfigured
	}
	return updates, nil
}

// Test checks the stored URL and token against GET /api/v1/info.
func (s *Service) Test(ctx context.Context) error {
	cfg, err := s.repo.Get(ctx)
	if err != nil {
		return err
	}
	c, err := s.clientFor(cfg)
	if err != nil {
		return err
	}
	return c.Info(ctx)
}

func (s *Service) clientFor(cfg *entities.MediaMaidConfig) (*client, error) {
	if cfg.URL == "" || cfg.EncryptedToken == "" {
		return nil, ErrNotConfigured
	}
	token, err := s.crypto.Decrypt(cfg.EncryptedToken)
	if err != nil {
		return nil, err
	}
	return newClient(cfg.URL, token), nil
}

func normalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", invalid("Media Maid URL must be a valid http(s) URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", invalid("Media Maid URL must use http or https")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", invalid("Media Maid URL must not contain credentials, a query or a fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func cleanCategoryKinds(values []entities.MediaMaidCategoryKind) ([]entities.MediaMaidCategoryKind, error) {
	if len(values) > maxMappings {
		return nil, invalid("at most %d category mappings are allowed", maxMappings)
	}
	out := make([]entities.MediaMaidCategoryKind, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		category := strings.TrimSpace(value.Category)
		kind := strings.TrimSpace(value.Kind)
		if category == "" || len([]rune(category)) > maxCategoryLength || hasControl(category) {
			return nil, invalid("category mapping needs a category of at most 100 characters")
		}
		if kind != entities.MediaMaidKindMovie && kind != entities.MediaMaidKindEpisode {
			return nil, invalid("category %q has an unknown kind %q (use movie or episode)", category, kind)
		}
		key := strings.ToLower(category)
		if seen[key] {
			return nil, invalid("category %q is mapped more than once", category)
		}
		seen[key] = true
		out = append(out, entities.MediaMaidCategoryKind{Category: category, Kind: kind})
	}
	return out, nil
}

func cleanPathMappings(values []entities.MediaMaidPathMapping) ([]entities.MediaMaidPathMapping, error) {
	if len(values) > maxMappings {
		return nil, invalid("at most %d path mappings are allowed", maxMappings)
	}
	out := make([]entities.MediaMaidPathMapping, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		from := strings.TrimSpace(value.From)
		to := strings.TrimSpace(value.To)
		if from == "" || to == "" || len(from) > maxPathLength || len(to) > maxPathLength || hasControl(from) || hasControl(to) {
			return nil, invalid("path mapping needs a worker path and a Media Maid path of at most 500 characters")
		}
		if seen[from] {
			return nil, invalid("worker path %q is mapped more than once", from)
		}
		seen[from] = true
		out = append(out, entities.MediaMaidPathMapping{From: from, To: to})
	}
	return out, nil
}

func hasControl(value string) bool {
	return strings.IndexFunc(value, unicode.IsControl) >= 0
}
