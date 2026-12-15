package task_metadata

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/services/releaseparse"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
)

const (
	maxMetadataNameLength        = 255
	maxMetadataReleaseDateLength = 50
	maxImageURLLength            = 2048
	// maxExternalIDLength matches the task_metadata.external_id column
	maxExternalIDLength = 100
)

// ErrNoProviderResults is returned when a provider search finds nothing to apply
var ErrNoProviderResults = errors.New("provider returned no results")

// carrierGradeNAT (RFC 6598) hosts VPN overlays such as Tailscale; it is not
// covered by net.IP.IsPrivate but is just as internal.
var carrierGradeNAT = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// MetadataPatch lists the metadata fields a caller wants to change; nil
// fields are left untouched.
type MetadataPatch struct {
	Name            *string
	Description     *string
	ReleaseDate     *string
	ImagePositionY  *float64
	ImageBrightness *float64
}

// WarningNoCloseMatch is the RefreshResult.WarningReason when no candidate
// title was close enough to the query to apply
const WarningNoCloseMatch = "no_close_match"

// RefreshResult is the outcome of RefreshFromProvider
type RefreshResult struct {
	Query string
	// Queries are the alternative titles searched when Query has several,
	// as in "Hades II / Hades 2"
	Queries []string
	// Year is the release year parsed from the name, used to rank the results
	Year       string
	Candidates int
	// Results are the ranked candidates, set only when nothing was applied
	Results []MetadataProviderSearchResult
	// Applied is the entry applied, nil when no candidate was a close match
	Applied *MetadataProviderSearchResult
	// Similarity is how close the title of the applied entry, or of the best
	// candidate when nothing was applied, is to the query (0 to 1)
	Similarity float64
	// Warning explains why nothing was applied, or what went wrong applying
	Warning       string
	WarningReason string
	// Metadata is the metadata after the change; nil when nothing was applied
	Metadata *entities.TaskMetadata
}

// Validate checks every field before anything is written
func (p MetadataPatch) Validate() error {
	if p.Name != nil && len(*p.Name) > maxMetadataNameLength {
		return fmt.Errorf("%w: name must have at most %d characters", apierrors.ErrInvalidInput, maxMetadataNameLength)
	}
	if p.ReleaseDate != nil && len(*p.ReleaseDate) > maxMetadataReleaseDateLength {
		return fmt.Errorf("%w: release_date must have at most %d characters", apierrors.ErrInvalidInput, maxMetadataReleaseDateLength)
	}
	if p.ImagePositionY != nil && (*p.ImagePositionY < 0 || *p.ImagePositionY > 100) {
		return fmt.Errorf("%w: image_position_y must be between 0 and 100", apierrors.ErrInvalidInput)
	}
	if p.ImageBrightness != nil && (*p.ImageBrightness < 15 || *p.ImageBrightness > 85) {
		return fmt.Errorf("%w: image_brightness must be between 15 and 85", apierrors.ErrInvalidInput)
	}
	return nil
}

// IsEmpty reports whether the patch changes nothing
func (p MetadataPatch) IsEmpty() bool {
	return p.Name == nil && p.Description == nil && p.ReleaseDate == nil && p.ImagePositionY == nil && p.ImageBrightness == nil
}

// PatchMetadata updates only the fields set in patch, creating the metadata
// row when the task has none yet.
func (s *Service) PatchMetadata(ctx context.Context, taskHash string, patch MetadataPatch) (*entities.TaskMetadata, error) {
	if err := validateTaskHash(taskHash); err != nil {
		return nil, fmt.Errorf("%w: %v", apierrors.ErrInvalidInput, err)
	}
	if err := patch.Validate(); err != nil {
		return nil, err
	}

	updates := map[string]any{}
	if patch.Name != nil {
		updates["name"] = strings.TrimSpace(*patch.Name)
	}
	if patch.Description != nil {
		updates["description"] = *patch.Description
	}
	if patch.ReleaseDate != nil {
		updates["release_date"] = strings.TrimSpace(*patch.ReleaseDate)
	}
	if patch.ImagePositionY != nil {
		updates["image_position_y"] = *patch.ImagePositionY
	}
	if patch.ImageBrightness != nil {
		updates["image_brightness"] = *patch.ImageBrightness
	}
	if len(updates) > 0 {
		updates["updated_at"] = time.Now()
	}

	model, err := s.repo.Patch(ctx, taskHash, updates)
	if err != nil {
		return nil, err
	}
	return s.modelToEntity(model), nil
}

// ValidateImage checks that data is an allowed image and returns its content type
func (s *Service) ValidateImage(data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("%w: image is empty", apierrors.ErrInvalidInput)
	}
	if len(data) > MaxFileSize {
		return "", fmt.Errorf("%w: image exceeds the maximum size of %d bytes", apierrors.ErrInvalidInput, MaxFileSize)
	}
	contentType := normalizeContentType(http.DetectContentType(data))
	if !s.isAllowedMimeType(contentType) {
		return "", fmt.Errorf("%w: image must be JPEG, PNG, GIF or WebP, got %s", apierrors.ErrInvalidInput, contentType)
	}
	return contentType, nil
}

// SetImage stores data as the task's image, replacing the previous one
func (s *Service) SetImage(ctx context.Context, taskHash string, data []byte) (*entities.TaskMetadata, error) {
	if err := validateTaskHash(taskHash); err != nil {
		return nil, fmt.Errorf("%w: %v", apierrors.ErrInvalidInput, err)
	}
	contentType, err := s.ValidateImage(data)
	if err != nil {
		return nil, err
	}

	filename := fmt.Sprintf("%s_manual_%s%s", taskHash, uuid.NewString(), s.selectImageExtension("", contentType))
	filePath, absFilePath, err := s.buildUploadPath(filename)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(absFilePath, data, 0o600); err != nil {
		return nil, fmt.Errorf("failed to save image: %w", err)
	}

	previous, err := s.repo.GetByTaskHash(ctx, taskHash)
	if err != nil {
		s.removeImageFile(absFilePath)
		return nil, err
	}

	model, err := s.repo.Patch(ctx, taskHash, map[string]any{"image_path": filePath, "updated_at": time.Now()})
	if err != nil {
		s.removeImageFile(absFilePath)
		return nil, err
	}
	if previous != nil && previous.ImagePath != filePath {
		s.removeValidatedImageFile(previous.ImagePath)
	}
	return s.modelToEntity(model), nil
}

// FetchImageURL downloads an image from a public https URL. Only images are
// accepted, redirects are not followed and the dialer refuses private,
// loopback and link-local addresses, so the URL cannot reach internal hosts.
func (s *Service) FetchImageURL(ctx context.Context, rawURL string) ([]byte, error) {
	parsedURL, err := validatePublicImageURL(rawURL)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid image_url", apierrors.ErrInvalidInput)
	}
	resp, err := s.imageURLClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to download image: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to download image, status code: %d", resp.StatusCode)
	}
	body, _, err := s.readAndValidateRemoteImage(resp)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", apierrors.ErrInvalidInput, err)
	}
	return body, nil
}

func validatePublicImageURL(rawURL string) (*url.URL, error) {
	rawURL = strings.TrimSpace(rawURL)
	if len(rawURL) > maxImageURLLength {
		return nil, fmt.Errorf("%w: image_url is too long", apierrors.ErrInvalidInput)
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid image_url", apierrors.ErrInvalidInput)
	}
	switch {
	case parsedURL.Scheme != "https":
		return nil, fmt.Errorf("%w: image_url must use https", apierrors.ErrInvalidInput)
	case parsedURL.Hostname() == "":
		return nil, fmt.Errorf("%w: image_url has no host", apierrors.ErrInvalidInput)
	case parsedURL.User != nil:
		return nil, fmt.Errorf("%w: image_url must not carry credentials", apierrors.ErrInvalidInput)
	case parsedURL.Port() != "" && parsedURL.Port() != "443":
		return nil, fmt.Errorf("%w: image_url must use the default https port", apierrors.ErrInvalidInput)
	}
	if ip := net.ParseIP(parsedURL.Hostname()); ip != nil && isDisallowedRemoteIP(ip) {
		return nil, fmt.Errorf("%w: image_url points to a private address", apierrors.ErrInvalidInput)
	}
	parsedURL.Fragment = ""
	return parsedURL, nil
}

// newImageURLClient builds the client for user-supplied image URLs. The IP
// check runs in the dialer, after DNS resolution, so a host that resolves (or
// rebinds) to an internal address is refused as well.
func newImageURLClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: httpTimeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if isDisallowedRemoteIP(net.ParseIP(host)) {
				return errors.New("image_url resolves to a disallowed address")
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: httpTimeout,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         dialer.DialContext,
			TLSHandshakeTimeout: httpTimeout,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// AutoSearch turns a release name into a provider query and the release year
// it names, if any. The year stays out of the query (see SearchProviderTitle),
// and the raw name is the query when parsing finds no title.
func AutoSearch(rawName string) (query, year string) {
	parsed := releaseparse.Parse(rawName)
	if title := strings.TrimSpace(parsed.Title); title != "" {
		return title, parsed.Year
	}
	return strings.TrimSpace(rawName), ""
}

// RefreshFromProvider searches providerName for the release name and applies
// the best ranked result, but only when its title is a close match for the
// query (see TitleSimilarity). Otherwise nothing changes and the result
// carries the candidates and a WarningNoCloseMatch warning, so a person or an
// agent can choose one.
func (s *Service) RefreshFromProvider(ctx context.Context, providerName, taskHash, rawName string) (*RefreshResult, error) {
	query, year := AutoSearch(rawName)
	ranked, err := s.searchTitles(ctx, providerName, query, year)
	if err != nil {
		return nil, err
	}
	if len(ranked) == 0 {
		return nil, fmt.Errorf("%w for %q", ErrNoProviderResults, query)
	}

	refreshed := &RefreshResult{Query: query, Year: year, Candidates: len(ranked), Similarity: ranked[0].similarity}
	if queries := AlternativeTitles(query); len(queries) > 1 {
		refreshed.Queries = queries
	}
	best := ranked[0]
	if !best.CloseMatch {
		refreshed.Results = make([]MetadataProviderSearchResult, len(ranked))
		for i, result := range ranked {
			refreshed.Results[i] = result.MetadataProviderSearchResult
		}
		refreshed.WarningReason = WarningNoCloseMatch
		refreshed.Warning = fmt.Sprintf("no candidate title is close enough to %q to apply (best: %q), so nothing was changed", query, best.Title)
		return refreshed, nil
	}

	applied, err := s.ApplyProviderSelectionWithFallback(ctx, providerName, taskHash, best.ID, &MetadataProviderSelection{
		ID:          best.ID,
		Title:       best.Title,
		ReleaseDate: best.ReleaseDate,
		Description: best.Description,
		ImageID:     best.ImageID,
		ImageURL:    best.ImageURL,
	})
	if err != nil {
		return nil, err
	}
	refreshed.Applied = &best.MetadataProviderSearchResult
	refreshed.Metadata, refreshed.Warning, refreshed.WarningReason = applied.Metadata, applied.Warning, applied.WarningReason
	return refreshed, nil
}
