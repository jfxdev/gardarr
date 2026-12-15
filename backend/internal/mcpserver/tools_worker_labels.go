package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type deleteWorkerLabelsInput struct {
	WorkerID string   `json:"worker_id" jsonschema:"worker UUID, from list_workers"`
	Names    []string `json:"names" jsonschema:"exact names as listed for the worker; surrounding spaces and case are kept"`
}

type applyCategoryDefaultTagsInput struct {
	CategoryID string `json:"category_id" jsonschema:"category id from list_categories"`
	WorkerID   string `json:"worker_id,omitempty" jsonschema:"only this worker; every worker when omitted"`
}

// registerWorkerLabelTools exposes the categories and tags that exist inside
// each worker's qBittorrent, which can differ from Gardarr's own.
func registerWorkerLabelTools(r *registry) {
	workers := r.deps.Workers
	categories := r.deps.Categories

	addTool(r, accessRead, &mcp.Tool{
		Name: "list_worker_categories",
		Description: "List the categories that exist inside one worker's qBittorrent, by exact name, with save path and torrent count. " +
			"Unlike list_categories, this includes categories Gardarr does not manage; untrimmed marks names with surrounding spaces.",
	}, func(ctx context.Context, in workerIDInput) (any, error) {
		list, err := workers.ListWorkerCategories(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"worker_id": in.WorkerID, "categories": list}, nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name: "list_worker_tags",
		Description: "List the tags that exist inside one worker's qBittorrent, by exact name, including tags no torrent carries. " +
			"untrimmed marks names with surrounding spaces.",
	}, func(ctx context.Context, in workerIDInput) (any, error) {
		list, err := workers.ListWorkerTags(ctx, in.WorkerID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"worker_id": in.WorkerID, "tags": list}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "delete_worker_categories",
		Description: "Remove categories from one worker's qBittorrent by exact name, without trimming. Torrents in them are left " +
			"without a category; no file is deleted. Gardarr's categories and other workers are untouched. Names with " +
			"unrequested subcategories are refused. The result is verified: deleted, not_found, failed and also_removed.",
		Annotations: destructive(),
	}, func(ctx context.Context, in deleteWorkerLabelsInput) (any, error) {
		return workers.DeleteWorkerCategories(ctx, in.WorkerID, in.Names)
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "delete_worker_tags",
		Description: "Remove tags from one worker's qBittorrent by exact name, without trimming, detaching them from its torrents. " +
			"Gardarr's tags and other workers are untouched; use delete_tag to remove a tag everywhere. A name with surrounding " +
			"spaces is refused while its trimmed form also exists unrequested. The result is verified: deleted, not_found, " +
			"failed and also_removed.",
		Annotations: destructive(),
	}, func(ctx context.Context, in deleteWorkerLabelsInput) (any, error) {
		return workers.DeleteWorkerTags(ctx, in.WorkerID, in.Names)
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "apply_category_default_tags",
		Description: "Add a category's default tags to the existing torrents in that qBittorrent category (matched ignoring case " +
			"and surrounding spaces), on one worker or all. Only adds: manual tags stay, and a scoped tag is skipped where the " +
			"torrent already holds another value of its scope. Safe to repeat. Reports updated, skipped and failed torrents per worker.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in applyCategoryDefaultTagsInput) (any, error) {
		category, err := categories.GetCategoryByID(ctx, in.CategoryID)
		if err != nil {
			return nil, err
		}
		return workers.ApplyCategoryDefaultTags(ctx, category.Name, category.DefaultTags, in.WorkerID)
	})
}
