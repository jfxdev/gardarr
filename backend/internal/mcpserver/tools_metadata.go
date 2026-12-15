package mcpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/models"
	task_metadata "github.com/jfxdev/gardarr/internal/services/task_metadata"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxImageSize keeps a base64 image (4/3 larger) under maxRequestBodyBytes
const maxImageSize = 5 * 1024 * 1024

const metadataSourceNone = "none"

// maxSearchDescription caps each search result's description so a page of
// candidates stays small; the applied entry keeps the full text.
const maxSearchDescription = 500

// maxRefreshResults caps the candidates refresh_metadata returns when it
// applies nothing
const maxRefreshResults = 10

var errMetadataUnavailable = errors.New("torrent metadata is not available")

type searchMetadataInput struct {
	torrentRef
	Provider string `json:"provider,omitempty" jsonschema:"tgdb (games) or tmdb (movies and series); defaults to the metadata source of the torrent's category"`
	Query    string `json:"query,omitempty" jsonschema:"search text sent verbatim; defaults to a title parsed from the torrent name"`
}

type setMetadataInput struct {
	torrentRef
	Provider   string `json:"provider,omitempty" jsonschema:"tgdb or tmdb; defaults to the metadata source of the torrent's category"`
	ExternalID string `json:"external_id" jsonschema:"id of the provider entry, as returned by search_metadata"`
}

type refreshMetadataInput struct {
	torrentRef
	Provider string `json:"provider,omitempty" jsonschema:"tgdb or tmdb; defaults to the metadata source of the torrent's category"`
}

type updateMetadataInput struct {
	torrentRef
	Name            *string  `json:"name,omitempty" jsonschema:"display title (max 255 characters); empty string clears it"`
	Description     *string  `json:"description,omitempty" jsonschema:"description; empty string clears it"`
	ReleaseDate     *string  `json:"release_date,omitempty" jsonschema:"release date as free text, e.g. 2006-02-17 (max 50 characters)"`
	ImageURL        string   `json:"image_url,omitempty" jsonschema:"public https URL of a JPEG, PNG, GIF or WebP image to download as the cover"`
	ImageBase64     string   `json:"image_base64,omitempty" jsonschema:"base64-encoded JPEG, PNG, GIF or WebP cover (max 5 MB)"`
	RemoveImage     bool     `json:"remove_image,omitempty" jsonschema:"delete the current cover"`
	ImagePositionY  *float64 `json:"image_position_y,omitempty" jsonschema:"vertical focus of the cover in percent, 0-100"`
	ImageBrightness *float64 `json:"image_brightness,omitempty" jsonschema:"cover brightness in percent, 15-85"`
}

// metadataState is the metadata of one torrent as returned by every metadata tool
type metadataState struct {
	WorkerID    string `json:"worker_id"`
	Hash        string `json:"hash"`
	TorrentName string `json:"torrent_name"`
	Category    string `json:"category,omitempty"`
	// CategoryProvider is the provider used when a tool gets no provider
	CategoryProvider string                       `json:"category_provider,omitempty"`
	HasMetadata      bool                         `json:"has_metadata"`
	Metadata         *models.TaskMetadataResponse `json:"metadata"`
	Warning          string                       `json:"warning,omitempty"`
	WarningReason    string                       `json:"warning_reason,omitempty"`
}

type refreshMetadataResult struct {
	metadataState
	Query      string   `json:"query"`
	Queries    []string `json:"queries,omitempty"`
	Year       string   `json:"year,omitempty"`
	Candidates int      `json:"candidates"`
	// Similarity is how close the applied entry, or the best candidate, is to the query
	Similarity float64                                      `json:"similarity"`
	Applied    *task_metadata.MetadataProviderSearchResult  `json:"applied"`
	Results    []task_metadata.MetadataProviderSearchResult `json:"results,omitempty"`
}

// hasMetadata reports whether a torrent carries more than a display name: a
// cover, a description or an entry applied from a provider. The add-torrent
// form saves a display name for every torrent, so a name alone does not count.
func hasMetadata(metadata *entities.TaskMetadata) bool {
	return metadata != nil && (metadata.ImagePath != "" || metadata.Description != "" || metadata.Source != "")
}

// shortenDescriptions caps every result's description at maxSearchDescription
// characters, marking a cut with an ellipsis.
func shortenDescriptions(results []task_metadata.MetadataProviderSearchResult) []task_metadata.MetadataProviderSearchResult {
	shortened := make([]task_metadata.MetadataProviderSearchResult, len(results))
	for i, result := range results {
		result.Description = shorten(result.Description, maxSearchDescription)
		shortened[i] = result
	}
	return shortened
}

func shorten(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

func registerMetadataTools(r *registry) {
	meta := r.deps.Metadata

	addTool(r, accessRead, &mcp.Tool{
		Name: "get_metadata",
		Description: "Get the metadata Gardarr shows for a torrent: display title, description, release date, cover image URL and image settings, " +
			"plus source and external_id (the provider entry it was applied from; both empty when only edited by hand, and external_id empty " +
			"for metadata applied before Gardarr 1.2) and image_source (the provider the cover came from, or manual). " +
			"has_metadata is true when there is a cover, a description or a provider entry; a display title alone does not count. " +
			"Metadata is stored per info-hash, so it is shared by every worker holding the same torrent.",
	}, func(ctx context.Context, in torrentRef) (any, error) {
		target, err := r.findMetadataTarget(ctx, in)
		if err != nil {
			return nil, err
		}
		return r.metadataStateOf(ctx, in.WorkerID, target)
	})

	addTool(r, accessRead, &mcp.Tool{
		Name: "search_metadata",
		Description: "Search a metadata provider (tgdb for games, tmdb for movies and series) for candidates to apply with set_metadata. " +
			"Without query, the title is parsed from the torrent name: alternative titles in it (\"Hades II / Hades 2\") are searched one by " +
			"one and returned as queries, a release year is returned as year, and the results are ranked with close_match set on those whose " +
			"title is close to the parsed one (roman and arabic numerals count as equal, a subtitle after \":\" is optional), then the entries " +
			"released that year. An explicit query is sent verbatim and keeps the provider's order. Each result has its external id, title, " +
			"release date, description (cut at 500 characters), image and, for tgdb, platform (e.g. PC or Sony Playstation 2).",
	}, func(ctx context.Context, in searchMetadataInput) (any, error) {
		target, err := r.findMetadataTarget(ctx, in.torrentRef)
		if err != nil {
			return nil, err
		}
		provider, err := target.provider(in.Provider)
		if err != nil {
			return nil, err
		}

		query := strings.TrimSpace(in.Query)
		if query != "" {
			results, err := meta.SearchProvider(ctx, provider, query)
			if err != nil {
				return nil, err
			}
			return map[string]any{"provider": provider, "query": query, "results": shortenDescriptions(results)}, nil
		}

		query, year := task_metadata.AutoSearch(target.task.Name)
		results, err := meta.SearchProviderTitle(ctx, provider, query, year)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"provider": provider, "query": query, "results": shortenDescriptions(results)}
		if queries := task_metadata.AlternativeTitles(query); len(queries) > 1 {
			out["queries"] = queries
		}
		if year != "" {
			out["year"] = year
		}
		return out, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "set_metadata",
		Description: "Apply a provider entry (an external_id from search_metadata) to a torrent: title, release date, description and cover are " +
			"replaced by the provider's. Use it when the automatic match is wrong or missing. Returns the metadata after the change.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in setMetadataInput) (any, error) {
		externalID := strings.TrimSpace(in.ExternalID)
		if externalID == "" {
			return nil, errors.New("external_id is required")
		}
		target, err := r.findMetadataTarget(ctx, in.torrentRef)
		if err != nil {
			return nil, err
		}
		provider, err := target.provider(in.Provider)
		if err != nil {
			return nil, err
		}

		applied, err := meta.ApplyProviderSelection(ctx, provider, target.task.Hash, externalID)
		if err != nil {
			return nil, err
		}
		state, err := r.metadataStateOf(ctx, in.WorkerID, target)
		if err != nil {
			return nil, err
		}
		state.Warning, state.WarningReason = applied.Warning, applied.WarningReason
		return state, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "refresh_metadata",
		Description: "Search the provider again with a title parsed from the torrent's current name, ranked as search_metadata does without " +
			fmt.Sprintf("query, and apply the best result only when it is a close match (similarity, 0 to 1, of at least %.1f). ", task_metadata.MinTitleSimilarity) +
			fmt.Sprintf("Otherwise nothing changes: applied is null, warning_reason is %s and results lists the candidates (at most %d) ", task_metadata.WarningNoCloseMatch, maxRefreshResults) +
			"to choose from with set_metadata. " +
			"Returns the query, the alternative titles searched (queries), the year, the number of candidates, the similarity of the best one, " +
			"the entry applied and the metadata after the call.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in refreshMetadataInput) (any, error) {
		target, err := r.findMetadataTarget(ctx, in.torrentRef)
		if err != nil {
			return nil, err
		}
		provider, err := target.provider(in.Provider)
		if err != nil {
			return nil, err
		}

		refreshed, err := meta.RefreshFromProvider(ctx, provider, target.task.Hash, target.task.Name)
		if err != nil {
			return nil, err
		}
		state, err := r.metadataStateOf(ctx, in.WorkerID, target)
		if err != nil {
			return nil, err
		}
		state.Warning, state.WarningReason = refreshed.Warning, refreshed.WarningReason
		out := refreshMetadataResult{
			metadataState: *state,
			Query:         refreshed.Query,
			Queries:       refreshed.Queries,
			Year:          refreshed.Year,
			Candidates:    refreshed.Candidates,
			Similarity:    math.Round(refreshed.Similarity*100) / 100,
		}
		if refreshed.Applied != nil {
			applied := *refreshed.Applied
			applied.Description = shorten(applied.Description, maxSearchDescription)
			out.Applied = &applied
			return out, nil
		}
		out.Warning += "; choose one of results and apply it with set_metadata"
		results := refreshed.Results
		if len(results) > maxRefreshResults {
			results = results[:maxRefreshResults]
		}
		out.Results = shortenDescriptions(results)
		return out, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "update_metadata",
		Description: "Edit a torrent's metadata by hand. Only the fields sent change. The cover can be replaced from image_url or image_base64, " +
			"or deleted with remove_image (send at most one of the three); a new cover has image_source manual, while source and " +
			"external_id keep naming the provider entry the other fields came from. Returns the metadata after the change.",
		Annotations: nonDestructive(),
	}, r.updateMetadata)
}

// updateMetadata validates, reads and downloads everything first so an invalid
// field, a broken image or a failing category lookup never leaves the
// metadata half updated.
func (r *registry) updateMetadata(ctx context.Context, in updateMetadataInput) (any, error) {
	meta := r.deps.Metadata
	patch := task_metadata.MetadataPatch{
		Name:            in.Name,
		Description:     in.Description,
		ReleaseDate:     in.ReleaseDate,
		ImagePositionY:  in.ImagePositionY,
		ImageBrightness: in.ImageBrightness,
	}
	if err := validateUpdateMetadata(in, patch); err != nil {
		return nil, err
	}
	target, err := r.findMetadataTarget(ctx, in.torrentRef)
	if err != nil {
		return nil, err
	}
	image, err := loadImage(ctx, meta, in)
	if err != nil {
		return nil, err
	}

	hash := target.task.Hash
	if !patch.IsEmpty() {
		if _, err := meta.PatchMetadata(ctx, hash, patch); err != nil {
			return nil, err
		}
	}
	if image != nil {
		if _, err := meta.SetImage(ctx, hash, image); err != nil {
			return nil, err
		}
	}
	if in.RemoveImage {
		if err := removeImage(ctx, meta, hash); err != nil {
			return nil, err
		}
	}
	return r.metadataStateOf(ctx, in.WorkerID, target)
}

func validateUpdateMetadata(in updateMetadataInput, patch task_metadata.MetadataPatch) error {
	imageSources := 0
	for _, set := range []bool{in.ImageURL != "", in.ImageBase64 != "", in.RemoveImage} {
		if set {
			imageSources++
		}
	}
	if imageSources > 1 {
		return errors.New("send at most one of image_url, image_base64 and remove_image")
	}
	if imageSources == 0 && patch.IsEmpty() {
		return errors.New("nothing to update")
	}
	return patch.Validate()
}

// loadImage returns the new cover sent by the caller, or nil when none was sent
func loadImage(ctx context.Context, meta *task_metadata.Service, in updateMetadataInput) ([]byte, error) {
	switch {
	case in.ImageBase64 != "":
		image, err := decodeImage(in.ImageBase64)
		if err != nil {
			return nil, err
		}
		if _, err := meta.ValidateImage(image); err != nil {
			return nil, err
		}
		return image, nil
	case in.ImageURL != "":
		return meta.FetchImageURL(ctx, in.ImageURL)
	default:
		return nil, nil
	}
}

// removeImage deletes the cover; a torrent without one is left as is
func removeImage(ctx context.Context, meta *task_metadata.Service, taskHash string) error {
	current, err := meta.GetByTaskHash(ctx, taskHash)
	if err != nil || current == nil || current.ImagePath == "" {
		return err
	}
	return meta.DeleteImage(ctx, taskHash)
}

// findTorrent loads a torrent from its worker, which also proves the hash
// belongs to that worker before any metadata is written for it. Every metadata
// tool calls it first, so it also reports a missing metadata service.
func (r *registry) findTorrent(ctx context.Context, ref torrentRef) (*entities.Task, error) {
	if r.deps.Metadata == nil {
		return nil, errMetadataUnavailable
	}
	if strings.TrimSpace(ref.WorkerID) == "" || strings.TrimSpace(ref.Hash) == "" {
		return nil, errors.New("worker_id and hash are required")
	}
	return r.deps.Workers.GetWorkerTask(ctx, ref.WorkerID, strings.TrimSpace(ref.Hash))
}

// metadataTarget is a torrent with everything a metadata tool reads before
// writing, so a failing read never follows a completed write.
type metadataTarget struct {
	task *entities.Task
	// categoryProvider is the metadata source of the torrent's category, or ""
	categoryProvider string
}

// findMetadataTarget loads the torrent and the metadata source of the Gardarr
// category whose name matches its qBittorrent category ignoring case.
func (r *registry) findMetadataTarget(ctx context.Context, ref torrentRef) (*metadataTarget, error) {
	task, err := r.findTorrent(ctx, ref)
	if err != nil {
		return nil, err
	}
	target := &metadataTarget{task: task}
	if task.Category == "" || r.deps.Categories == nil {
		return target, nil
	}
	category, err := r.deps.Categories.FindCategoryByName(ctx, task.Category)
	if err != nil {
		return nil, fmt.Errorf("look up category %q: %w", task.Category, err)
	}
	if category != nil && category.MetadataSource != metadataSourceNone {
		target.categoryProvider = category.MetadataSource
	}
	return target, nil
}

// provider returns the requested provider, or the category's when none was
// requested.
func (t *metadataTarget) provider(requested string) (string, error) {
	if provider := strings.ToLower(strings.TrimSpace(requested)); provider != "" {
		return provider, nil
	}
	if t.categoryProvider == "" {
		return "", errors.New("the torrent's category has no metadata source; pass provider (tgdb or tmdb)")
	}
	return t.categoryProvider, nil
}

func (r *registry) metadataStateOf(ctx context.Context, workerID string, target *metadataTarget) (*metadataState, error) {
	metadata, err := r.deps.Metadata.GetByTaskHash(ctx, target.task.Hash)
	if err != nil {
		return nil, err
	}
	return &metadataState{
		WorkerID:         workerID,
		Hash:             target.task.Hash,
		TorrentName:      target.task.Name,
		Category:         target.task.Category,
		CategoryProvider: target.categoryProvider,
		HasMetadata:      hasMetadata(metadata),
		Metadata:         mappers.ToTaskMetadataResponse(metadata),
	}, nil
}

func decodeImage(encoded string) ([]byte, error) {
	encoded = strings.TrimSpace(encoded)
	if base64.StdEncoding.DecodedLen(len(encoded)) > maxImageSize+3 {
		return nil, errors.New("image too large (max 5MB)")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errors.New("image_base64 is not valid base64")
	}
	if len(data) > maxImageSize {
		return nil, errors.New("image too large (max 5MB)")
	}
	return data, nil
}
