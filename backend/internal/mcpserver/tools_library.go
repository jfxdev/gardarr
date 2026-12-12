package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type createTagInput struct {
	Name  string `json:"name" jsonschema:"tag name; use 'scope::value' for scoped tags"`
	Kind  string `json:"kind,omitempty" jsonschema:"tag (default) or scope"`
	Color string `json:"color,omitempty"`
	Icon  string `json:"icon,omitempty"`
}

type updateTagInput struct {
	ID    string  `json:"id" jsonschema:"tag id from list_tags"`
	Color *string `json:"color,omitempty" jsonschema:"empty string clears the color"`
	Icon  *string `json:"icon,omitempty" jsonschema:"empty string clears the icon"`
}

type renameTagInput struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type mergeTagsInput struct {
	Sources []string `json:"sources" jsonschema:"tags to merge and remove"`
	Target  string   `json:"target" jsonschema:"tag applied to every torrent holding any source"`
}

type deleteTagInput struct {
	Name string `json:"name"`
	Kind string `json:"kind,omitempty" jsonschema:"tag or scope"`
}

type categoryIDInput struct {
	ID string `json:"id" jsonschema:"category id from list_categories"`
}

type createCategoryInput struct {
	Name               string   `json:"name"`
	DefaultTags        []string `json:"default_tags,omitempty"`
	DefaultDirectories []string `json:"default_directories,omitempty"`
	PreferredWorkerID  string   `json:"preferred_worker_id,omitempty"`
	MetadataSource     string   `json:"metadata_source,omitempty" jsonschema:"none, tgdb or tmdb"`
	ReleaseType        string   `json:"release_type,omitempty" jsonschema:"none, movie, series, os, game, book, music, software, audiobook, comic, course, dataset, rom, podcast or anime"`
	Color              string   `json:"color,omitempty"`
	Icon               string   `json:"icon,omitempty"`
}

type updateCategoryInput struct {
	ID                 string   `json:"id"`
	DefaultTags        []string `json:"default_tags,omitempty"`
	DefaultDirectories []string `json:"default_directories,omitempty"`
	PreferredWorkerID  *string  `json:"preferred_worker_id,omitempty" jsonschema:"empty string clears the preferred worker"`
	MetadataSource     string   `json:"metadata_source,omitempty"`
	ReleaseType        string   `json:"release_type,omitempty"`
	Color              string   `json:"color,omitempty"`
	Icon               string   `json:"icon,omitempty"`
}

type listEventsInput struct {
	WorkerID string `json:"worker_id,omitempty"`
	Type     string `json:"type,omitempty" jsonschema:"exact event type, e.g. torrent.completed"`
	Group    string `json:"group,omitempty" jsonschema:"worker, torrent, schedule or report"`
	Search   string `json:"search,omitempty"`
	Limit    int    `json:"limit,omitempty" jsonschema:"page size (default 50, max 200)"`
	Offset   int    `json:"offset,omitempty"`
}

type eventIDInput struct {
	ID string `json:"id" jsonschema:"event UUID"`
}

func registerTagTools(r *registry) {
	tags := r.deps.Tags

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_tags",
		Description: "List tags known to Gardarr and seen on workers, with usage counts.",
	}, func(ctx context.Context, _ noInput) (any, error) {
		list, err := tags.ListTags(ctx)
		if err != nil {
			return nil, err
		}
		resp := make([]models.TagResponse, len(list))
		for i, t := range list {
			resp[i] = mappers.ToTagResponse(t, t.UsageCount)
		}
		return map[string]any{"tags": resp}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "create_tag",
		Description: "Create a tag (or scope) and register it on every worker.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in createTagInput) (any, error) {
		if err := validate(schemas.TagCreateRequest{Name: in.Name, Kind: in.Kind, Color: in.Color, Icon: in.Icon}); err != nil {
			return nil, err
		}
		created, err := tags.CreateTag(ctx, entities.Tag{Name: in.Name, Kind: tagKind(in.Kind), Color: in.Color, Icon: in.Icon})
		if err != nil {
			return nil, err
		}
		return mappers.ToTagResponse(created, 0), nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "update_tag",
		Description: "Change a tag's color or icon.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in updateTagInput) (any, error) {
		if err := validate(schemas.TagUpdateRequest{Color: in.Color, Icon: in.Icon}); err != nil {
			return nil, err
		}
		existing, err := tags.GetTagByID(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		updated := *existing
		if in.Color != nil {
			updated.Color = *in.Color
		}
		if in.Icon != nil {
			updated.Icon = *in.Icon
		}
		result, err := tags.UpdateTag(ctx, updated)
		if err != nil {
			return nil, err
		}
		return mappers.ToTagResponse(result, 0), nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "rename_tag",
		Description: "Rename a tag on every torrent of every worker.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in renameTagInput) (any, error) {
		if err := validate(schemas.TagRenameRequest{From: in.From, To: in.To}); err != nil {
			return nil, err
		}
		failed, err := tags.RenameTag(ctx, in.From, in.To)
		if err != nil {
			return nil, err
		}
		return map[string]any{"failed_workers": failed}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "merge_tags",
		Description: "Apply target to every torrent holding any source tag, then remove the source tags.",
		Annotations: destructive(),
	}, func(ctx context.Context, in mergeTagsInput) (any, error) {
		if err := validate(schemas.TagMergeRequest{Sources: in.Sources, Target: in.Target}); err != nil {
			return nil, err
		}
		failed, err := tags.MergeTags(ctx, in.Sources, in.Target)
		if err != nil {
			return nil, err
		}
		return map[string]any{"failed_workers": failed}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "delete_tag",
		Description: "Delete a tag from every worker and from Gardarr.",
		Annotations: destructive(),
	}, func(ctx context.Context, in deleteTagInput) (any, error) {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, errors.New("name is required")
		}
		if in.Kind != "" && in.Kind != string(entities.TagKindTag) && in.Kind != string(entities.TagKindScope) {
			return nil, errors.New("kind must be 'tag' or 'scope'")
		}
		failed, err := tags.DeleteTag(ctx, entities.TagKind(in.Kind), name)
		if err != nil {
			return nil, err
		}
		return map[string]any{"failed_workers": failed}, nil
	})
}

func registerCategoryTools(r *registry) {
	categories := r.deps.Categories

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_categories",
		Description: "List Gardarr categories with their default tags, directories and preferred worker.",
	}, func(ctx context.Context, _ noInput) (any, error) {
		list, err := categories.ListCategories(ctx)
		if err != nil {
			return nil, err
		}
		resp := make([]models.CategoryResponse, len(list))
		for i, cat := range list {
			resp[i] = mappers.ToCategoryResponse(cat)
		}
		return map[string]any{"categories": resp}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "create_category",
		Description: "Create a Gardarr category.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in createCategoryInput) (any, error) {
		if err := validate(schemas.CategoryCreateRequest{
			Name:               in.Name,
			DefaultTags:        in.DefaultTags,
			DefaultDirectories: in.DefaultDirectories,
			PreferredWorkerID:  in.PreferredWorkerID,
			MetadataSource:     in.MetadataSource,
			ReleaseType:        in.ReleaseType,
			Color:              in.Color,
			Icon:               in.Icon,
		}); err != nil {
			return nil, err
		}
		created, err := categories.CreateCategory(ctx, entities.Category{
			Name:               in.Name,
			DefaultTags:        in.DefaultTags,
			DefaultDirectories: in.DefaultDirectories,
			PreferredWorkerID:  in.PreferredWorkerID,
			MetadataSource:     mappers.DefaultMetadataSource(in.MetadataSource),
			ReleaseType:        mappers.DefaultReleaseType(in.ReleaseType),
			Color:              in.Color,
			Icon:               in.Icon,
		})
		if err != nil {
			return nil, err
		}
		return mappers.ToCategoryResponse(created), nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "update_category",
		Description: "Update a category. The name is immutable; omitted fields are kept.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in updateCategoryInput) (any, error) {
		if err := validate(schemas.CategoryUpdateRequest{
			DefaultTags:        in.DefaultTags,
			DefaultDirectories: in.DefaultDirectories,
			PreferredWorkerID:  in.PreferredWorkerID,
			MetadataSource:     in.MetadataSource,
			ReleaseType:        in.ReleaseType,
			Color:              in.Color,
			Icon:               in.Icon,
		}); err != nil {
			return nil, err
		}
		existing, err := categories.GetCategoryByID(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		updated := *existing
		if in.PreferredWorkerID != nil {
			updated.PreferredWorkerID = *in.PreferredWorkerID
		}
		if in.DefaultTags != nil {
			updated.DefaultTags = in.DefaultTags
		}
		if in.DefaultDirectories != nil {
			updated.DefaultDirectories = in.DefaultDirectories
		}
		if in.MetadataSource != "" {
			updated.MetadataSource = in.MetadataSource
		}
		if in.ReleaseType != "" {
			updated.ReleaseType = in.ReleaseType
		}
		if in.Color != "" {
			updated.Color = in.Color
		}
		if in.Icon != "" {
			updated.Icon = in.Icon
		}
		result, err := categories.UpdateCategory(ctx, updated)
		if err != nil {
			return nil, err
		}
		return mappers.ToCategoryResponse(result), nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "delete_category",
		Description: "Delete a Gardarr category. Torrents keep their qBittorrent category.",
		Annotations: destructive(),
	}, func(ctx context.Context, in categoryIDInput) (any, error) {
		if err := categories.DeleteCategory(ctx, in.ID); err != nil {
			return nil, err
		}
		return ok("category deleted")
	})
}

func registerEventTools(r *registry) {
	events := r.deps.Events

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_events",
		Description: "List the torrent, worker, schedule and report event history, newest first.",
	}, func(ctx context.Context, in listEventsInput) (any, error) {
		var workerID *uuid.UUID
		if in.WorkerID != "" {
			parsed, err := uuid.Parse(in.WorkerID)
			if err != nil {
				return nil, errors.New("worker_id must be a UUID")
			}
			workerID = &parsed
		}

		var eventTypes []string
		switch {
		case in.Type != "":
			eventTypes = []string{in.Type}
		case in.Group == "worker":
			eventTypes = constants.WorkerEventTypes
		case in.Group == "torrent":
			eventTypes = constants.TorrentEventTypes
		case in.Group == "schedule":
			eventTypes = constants.ScheduleEventTypes
		case in.Group == "report":
			eventTypes = constants.ReportEventTypes
		case in.Group != "":
			return nil, errors.New("group must be worker, torrent, schedule or report")
		}

		list, total, err := events.ListEvents(ctx, workerID, eventTypes, in.Search, clamp(in.Limit, 50, 200), max(in.Offset, 0))
		if err != nil {
			return nil, err
		}
		resp := make([]*models.EventResponse, len(list))
		for i, event := range list {
			resp[i] = mappers.ToEventResponse(event)
		}
		return models.ListEventsResponse{Events: resp, Total: int(total)}, nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "get_event",
		Description: "Get a single event by id.",
	}, func(ctx context.Context, in eventIDInput) (any, error) {
		id, err := uuid.Parse(in.ID)
		if err != nil {
			return nil, errors.New("id must be a UUID")
		}
		event, err := events.GetEventByUUID(ctx, id)
		if err != nil {
			return nil, err
		}
		return mappers.ToEventResponse(event), nil
	})
}

func tagKind(value string) entities.TagKind {
	if value == "" {
		return entities.TagKindTag
	}
	return entities.TagKind(value)
}
