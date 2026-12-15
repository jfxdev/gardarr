package mcpserver

import (
	"context"
	"encoding/base64"
	"errors"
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
	Query      string                                     `json:"query"`
	Candidates int                                        `json:"candidates"`
	Applied    task_metadata.MetadataProviderSearchResult `json:"applied"`
}

// hasMetadata reports whether a torrent carries more than a display name: a
// cover, a description or an entry applied from a provider.
func hasMetadata(metadata *entities.TaskMetadata) bool {
	return metadata != nil && (metadata.ImagePath != "" || metadata.Description != "" || metadata.Source != "")
}

func registerMetadataTools(r *registry) {
	meta := r.deps.Metadata

	addTool(r, accessRead, &mcp.Tool{
		Name: "get_metadata",
		Description: "Get the metadata Gardarr shows for a torrent: display title, description, release date, cover image URL and image settings, " +
			"plus source and external_id (the provider entry it was applied from; empty when only edited by hand). " +
			"Metadata is stored per info-hash, so it is shared by every worker holding the same torrent.",
	}, func(ctx context.Context, in torrentRef) (any, error) {
		task, err := r.findTorrent(ctx, in)
		if err != nil {
			return nil, err
		}
		return r.metadataStateOf(ctx, in.WorkerID, task)
	})

	addTool(r, accessRead, &mcp.Tool{
		Name: "search_metadata",
		Description: "Search a metadata provider (tgdb for games, tmdb for movies and series) for candidates to apply with set_metadata. " +
			"Without query, the title is parsed from the torrent name. Each result has its external id, title, release date, description and image.",
	}, func(ctx context.Context, in searchMetadataInput) (any, error) {
		task, err := r.findTorrent(ctx, in.torrentRef)
		if err != nil {
			return nil, err
		}
		provider, err := r.metadataProvider(ctx, task, in.Provider)
		if err != nil {
			return nil, err
		}

		query := strings.TrimSpace(in.Query)
		if query == "" {
			query = task_metadata.AutoSearchQuery(task.Name)
		}
		results, err := meta.SearchProvider(ctx, provider, query)
		if err != nil {
			return nil, err
		}
		if results == nil {
			results = []task_metadata.MetadataProviderSearchResult{}
		}
		return map[string]any{"provider": provider, "query": query, "results": results}, nil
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
		task, err := r.findTorrent(ctx, in.torrentRef)
		if err != nil {
			return nil, err
		}
		provider, err := r.metadataProvider(ctx, task, in.Provider)
		if err != nil {
			return nil, err
		}

		applied, err := meta.ApplyProviderSelection(ctx, provider, task.Hash, externalID)
		if err != nil {
			return nil, err
		}
		state, err := r.metadataStateOf(ctx, in.WorkerID, task)
		if err != nil {
			return nil, err
		}
		state.Warning, state.WarningReason = applied.Warning, applied.WarningReason
		return state, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "refresh_metadata",
		Description: "Search the provider again with a title parsed from the torrent's current name and apply the first result. " +
			"Returns the query, the number of candidates, the entry applied and the metadata after the change. " +
			"If the first result is wrong, use search_metadata and set_metadata.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in refreshMetadataInput) (any, error) {
		task, err := r.findTorrent(ctx, in.torrentRef)
		if err != nil {
			return nil, err
		}
		provider, err := r.metadataProvider(ctx, task, in.Provider)
		if err != nil {
			return nil, err
		}

		refreshed, err := meta.RefreshFromProvider(ctx, provider, task.Hash, task.Name)
		if err != nil {
			return nil, err
		}
		state, err := r.metadataStateOf(ctx, in.WorkerID, task)
		if err != nil {
			return nil, err
		}
		state.Warning, state.WarningReason = refreshed.Warning, refreshed.WarningReason
		return refreshMetadataResult{
			metadataState: *state,
			Query:         refreshed.Query,
			Candidates:    refreshed.Candidates,
			Applied:       refreshed.Applied,
		}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "update_metadata",
		Description: "Edit a torrent's metadata by hand. Only the fields sent change. The cover can be replaced from image_url or image_base64, " +
			"or deleted with remove_image (send at most one of the three). Returns the metadata after the change.",
		Annotations: nonDestructive(),
	}, r.updateMetadata)
}

// updateMetadata validates and downloads everything first so an invalid field
// or a broken image never leaves the metadata half updated.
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
	task, err := r.findTorrent(ctx, in.torrentRef)
	if err != nil {
		return nil, err
	}
	image, err := loadImage(ctx, meta, in)
	if err != nil {
		return nil, err
	}

	if !patch.IsEmpty() {
		if _, err := meta.PatchMetadata(ctx, task.Hash, patch); err != nil {
			return nil, err
		}
	}
	if image != nil {
		if _, err := meta.SetImage(ctx, task.Hash, image); err != nil {
			return nil, err
		}
	}
	if in.RemoveImage {
		if err := removeImage(ctx, meta, task.Hash); err != nil {
			return nil, err
		}
	}
	return r.metadataStateOf(ctx, in.WorkerID, task)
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

// categoryProvider returns the metadata source of the torrent's category, or
// "" when it has none.
func (r *registry) categoryProvider(ctx context.Context, task *entities.Task) string {
	if task.Category == "" || r.deps.Categories == nil {
		return ""
	}
	category, err := r.deps.Categories.GetCategoryByName(ctx, task.Category)
	if err != nil || category == nil || category.MetadataSource == metadataSourceNone {
		return ""
	}
	return category.MetadataSource
}

func (r *registry) metadataProvider(ctx context.Context, task *entities.Task, requested string) (string, error) {
	if provider := strings.ToLower(strings.TrimSpace(requested)); provider != "" {
		return provider, nil
	}
	if provider := r.categoryProvider(ctx, task); provider != "" {
		return provider, nil
	}
	return "", errors.New("the torrent's category has no metadata source; pass provider (tgdb or tmdb)")
}

func (r *registry) metadataStateOf(ctx context.Context, workerID string, task *entities.Task) (*metadataState, error) {
	metadata, err := r.deps.Metadata.GetByTaskHash(ctx, task.Hash)
	if err != nil {
		return nil, err
	}
	return &metadataState{
		WorkerID:         workerID,
		Hash:             task.Hash,
		TorrentName:      task.Name,
		Category:         task.Category,
		CategoryProvider: r.categoryProvider(ctx, task),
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
