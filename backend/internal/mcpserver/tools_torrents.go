package mcpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxTorrentFileSize = 5 * 1024 * 1024

type torrentRef struct {
	WorkerID string `json:"worker_id" jsonschema:"worker UUID"`
	Hash     string `json:"hash" jsonschema:"torrent info-hash"`
}

type listTorrentsInput struct {
	WorkerID string `json:"worker_id,omitempty" jsonschema:"only torrents of this worker"`
	State    string `json:"state,omitempty" jsonschema:"only torrents in this state (case-insensitive)"`
	Category string `json:"category,omitempty" jsonschema:"only torrents in this category"`
	Tag      string `json:"tag,omitempty" jsonschema:"only torrents carrying this tag"`
	Search   string `json:"search,omitempty" jsonschema:"case-insensitive substring of the torrent name"`
	// HasMetadata is a pointer so that false filters instead of meaning "unset"
	HasMetadata *bool `json:"has_metadata,omitempty" jsonschema:"true: only torrents with metadata (cover, description or provider entry); false: only torrents without"`
	Limit       int   `json:"limit,omitempty" jsonschema:"page size (default 50, max 500)"`
	Offset      int   `json:"offset,omitempty"`
}

type torrentSummary struct {
	WorkerID      string    `json:"worker_id"`
	Hash          string    `json:"hash"`
	Name          string    `json:"name"`
	DisplayName   string    `json:"display_name"`
	State         string    `json:"state"`
	Category      string    `json:"category,omitempty"`
	Tags          []string  `json:"tags,omitempty"`
	Size          int       `json:"size"`
	Progress      float64   `json:"progress"`
	Ratio         float64   `json:"ratio"`
	DownloadSpeed int       `json:"download_speed"`
	UploadSpeed   int       `json:"upload_speed"`
	Path          string    `json:"path"`
	AddedAt       time.Time `json:"added_at"`
	HasMetadata   bool      `json:"has_metadata"`
	// Metadata is a short view of the torrent's metadata, present exactly when
	// HasMetadata is true; get_metadata has all of it
	Metadata *metadataSummary `json:"metadata,omitempty"`
}

type metadataSummary struct {
	Source     string `json:"source,omitempty"`
	ExternalID string `json:"external_id,omitempty"`
	HasImage   bool   `json:"has_image"`
}

type addTorrentInput struct {
	WorkerID          string   `json:"worker_id" jsonschema:"worker that will download the torrent"`
	MagnetURI         string   `json:"magnet_uri,omitempty" jsonschema:"magnet link; provide this or torrent_file_base64"`
	TorrentFileBase64 string   `json:"torrent_file_base64,omitempty" jsonschema:"base64-encoded .torrent file (max 5 MB)"`
	FileName          string   `json:"file_name,omitempty" jsonschema:"name of the .torrent file"`
	Category          string   `json:"category,omitempty"`
	Directory         string   `json:"directory,omitempty" jsonschema:"save path"`
	Tags              []string `json:"tags,omitempty"`
}

type torrentActionInput struct {
	Action   string       `json:"action" jsonschema:"one of: stop, start, force_resume, force_recheck, force_reannounce, set_category, add_tags, add_tracker, remove_tracker, queue_top, queue_up, queue_down, queue_bottom"`
	Items    []torrentRef `json:"items" jsonschema:"torrents to act on (1-500), possibly across workers"`
	Category *string      `json:"category,omitempty" jsonschema:"required for set_category; empty string removes the category"`
	Tags     []string     `json:"tags,omitempty" jsonschema:"required for add_tags"`
	Trackers []string     `json:"trackers,omitempty" jsonschema:"required for add_tracker and remove_tracker"`
}

type deleteTorrentsInput struct {
	Items       []torrentRef `json:"items" jsonschema:"torrents to delete (1-500)"`
	DeleteFiles bool         `json:"delete_files,omitempty" jsonschema:"also delete downloaded data from disk"`
}

type setLocationInput struct {
	torrentRef
	Location string `json:"location" jsonschema:"new save path"`
}

type renameTorrentInput struct {
	torrentRef
	NewName string `json:"new_name"`
}

type setTorrentTagsInput struct {
	torrentRef
	Tags []string `json:"tags" jsonschema:"complete tag set; replaces existing tags"`
}

// tagsSet is the result of set_torrent_tags: the tags the torrent has after
// the change, read back from qBittorrent
type tagsSet struct {
	Message string   `json:"message"`
	Tags    []string `json:"tags"`
}

type setTorrentLimitsInput struct {
	torrentRef
	DownloadLimit            *int     `json:"download_limit,omitempty" jsonschema:"bytes/s; -1 or 0 for unlimited"`
	UploadLimit              *int     `json:"upload_limit,omitempty" jsonschema:"bytes/s; -1 or 0 for unlimited"`
	RatioLimit               *float64 `json:"ratio_limit,omitempty" jsonschema:"-2 global, -1 unlimited"`
	SeedingTimeLimit         *int     `json:"seeding_time_limit,omitempty" jsonschema:"minutes; -2 global, -1 unlimited"`
	InactiveSeedingTimeLimit *int     `json:"inactive_seeding_time_limit,omitempty" jsonschema:"minutes; -2 global, -1 unlimited"`
}

type setFilePriorityInput struct {
	torrentRef
	Indexes  []int `json:"indexes" jsonschema:"file indexes from list_torrent_files"`
	Priority int   `json:"priority" jsonschema:"0 skip, 1 normal, 6 high, 7 maximum"`
}

func registerTorrentTools(r *registry) {
	workers := r.deps.Workers

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_torrents",
		Description: "List torrents across workers with optional filters. Returns a compact summary per torrent, newest first, with the display_name Gardarr shows (the metadata title, or the torrent name) and, when has_metadata is true (a cover, description or provider entry), a metadata summary with its source. download_speed and upload_speed are in bytes per second, size in bytes, progress a percentage from 0 to 100.",
	}, func(ctx context.Context, in listTorrentsInput) (any, error) {
		var tasks []*entities.Task
		workerErrors := map[string]string{}
		if in.WorkerID != "" {
			result, err := workers.ListWorkerTasks(ctx, in.WorkerID)
			if err != nil {
				return nil, err
			}
			tasks = result
		} else {
			result, err := workers.ListWorkersTasks(ctx)
			if err != nil {
				return nil, err
			}
			tasks = result.Tasks
			if result.Errors != nil {
				workerErrors = result.Errors
			}
		}

		filtered := filterTorrents(tasks, in)
		sort.SliceStable(filtered, func(i, j int) bool { return filtered[i].CreatedAt.After(filtered[j].CreatedAt) })

		limit := clamp(in.Limit, 50, 500)
		offset := max(in.Offset, 0)
		page := []torrentSummary{}
		for i := offset; i < len(filtered) && len(page) < limit; i++ {
			page = append(page, summarize(filtered[i]))
		}

		return map[string]any{
			"total":         len(filtered),
			"offset":        offset,
			"torrents":      page,
			"worker_errors": workerErrors,
		}, nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "get_torrent",
		Description: "Get full details of a torrent, including its metadata (title, description, cover, source and external_id). network.download.speed and network.upload.speed are in bytes per second, network.*.amount and size in bytes, progress a percentage from 0 to 100.",
	}, func(ctx context.Context, in torrentRef) (any, error) {
		task, err := workers.GetWorkerTask(ctx, in.WorkerID, in.Hash)
		if err != nil {
			return nil, err
		}
		return mappers.ToTaskResponse(task), nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_torrent_files",
		Description: "List the files of a torrent with their index, size, progress and priority.",
	}, func(ctx context.Context, in torrentRef) (any, error) {
		files, err := workers.ListWorkerTaskFiles(ctx, in.WorkerID, in.Hash)
		if err != nil {
			return nil, err
		}
		return map[string]any{"files": mappers.ToTaskFilesResponse(files)}, nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_torrent_trackers",
		Description: "List the trackers of a torrent and their status.",
	}, func(ctx context.Context, in torrentRef) (any, error) {
		trackers, err := workers.ListWorkerTaskTrackers(ctx, in.WorkerID, in.Hash)
		if err != nil {
			return nil, err
		}
		return map[string]any{"trackers": mappers.ToTaskTrackersResponse(trackers)}, nil
	})

	addTool(r, accessRead, &mcp.Tool{
		Name:        "list_torrent_peers",
		Description: "List the peers currently connected to a torrent. dl_speed and up_speed are in bytes per second, downloaded and uploaded in bytes.",
	}, func(ctx context.Context, in torrentRef) (any, error) {
		peers, err := workers.ListWorkerTaskPeers(ctx, in.WorkerID, in.Hash)
		if err != nil {
			return nil, err
		}
		return map[string]any{"peers": mappers.ToTaskPeersResponse(peers)}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "add_torrent",
		Description: "Add a torrent to a worker from a magnet link or a base64-encoded .torrent file. The returned torrent carries the tags it has after the add, read back from qBittorrent; the call fails if a requested tag was not applied.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in addTorrentInput) (any, error) {
		hasMagnet, hasFile := in.MagnetURI != "", in.TorrentFileBase64 != ""
		if hasMagnet == hasFile {
			return nil, errors.New("provide exactly one of magnet_uri or torrent_file_base64")
		}

		var (
			task *entities.Task
			err  error
		)
		if hasMagnet {
			task, err = workers.CreateWorkerTask(ctx, in.WorkerID, schemas.TaskCreateSchema{
				MagnetURI: in.MagnetURI,
				Category:  in.Category,
				Directory: in.Directory,
				Tags:      in.Tags,
			})
		} else {
			var data []byte
			data, err = decodeTorrentFile(in.TorrentFileBase64)
			if err != nil {
				return nil, err
			}
			fileName := in.FileName
			if fileName == "" {
				fileName = "upload.torrent"
			}
			if !strings.EqualFold(filepath.Ext(fileName), ".torrent") {
				return nil, errors.New("file_name must have a .torrent extension")
			}
			task, err = workers.CreateWorkerTaskFromFile(ctx, in.WorkerID, fileName, data, schemas.TaskCreateFromFileSchema{
				Category:  in.Category,
				Directory: in.Directory,
				Tags:      in.Tags,
			})
		}
		if err != nil {
			return nil, err
		}
		return mappers.ToTaskResponse(task), nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "torrent_action",
		Description: "Apply one action to many torrents at once, possibly across workers. Use delete_torrents to delete.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in torrentActionInput) (any, error) {
		if in.Action == "delete" {
			return nil, errors.New("use the delete_torrents tool to delete torrents")
		}
		return runBulkAction(ctx, r, schemas.BulkTaskActionSchema{
			Action:   in.Action,
			Items:    toBulkItems(in.Items),
			Category: in.Category,
			Tags:     in.Tags,
			Trackers: in.Trackers,
		})
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "delete_torrents",
		Description: "Delete torrents from their workers. Set delete_files to also remove downloaded data from disk.",
		Annotations: destructive(),
	}, func(ctx context.Context, in deleteTorrentsInput) (any, error) {
		return runBulkAction(ctx, r, schemas.BulkTaskActionSchema{
			Action: "delete",
			Items:  toBulkItems(in.Items),
			Purge:  in.DeleteFiles,
		})
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "set_torrent_location",
		Description: "Move a torrent's data to a new save path.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in setLocationInput) (any, error) {
		schema := schemas.TaskSetLocationSchema{Location: in.Location}
		if err := validate(schema); err != nil {
			return nil, err
		}
		if err := workers.SetWorkerTaskLocation(ctx, in.WorkerID, in.Hash, schema); err != nil {
			return nil, err
		}
		return ok("location set")
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "rename_torrent",
		Description: "Rename a torrent.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in renameTorrentInput) (any, error) {
		schema := schemas.TaskRenameSchema{NewName: in.NewName}
		if err := validate(schema); err != nil {
			return nil, err
		}
		if err := workers.RenameWorkerTask(ctx, in.WorkerID, in.Hash, schema); err != nil {
			return nil, err
		}
		return ok("torrent renamed")
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "set_torrent_tags",
		Description: "Replace the complete tag set of a torrent. Returns the tags the torrent has afterwards, read back from qBittorrent; the call fails if they do not match the request. Use torrent_action add_tags to only add tags.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in setTorrentTagsInput) (any, error) {
		tags := in.Tags
		if tags == nil {
			tags = []string{}
		}
		applied, err := workers.SetWorkerTaskTags(ctx, in.WorkerID, in.Hash, schemas.TaskSetTagsSchema{Tags: tags})
		if err != nil {
			return nil, err
		}
		return tagsSet{Message: "tags set", Tags: applied}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "set_torrent_limits",
		Description: "Set a torrent's speed limits and/or share limits. Only provided fields change; omitted share limits fall back to the global setting.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in setTorrentLimitsInput) (any, error) {
		// Validate everything first so an invalid field never leaves the
		// torrent half updated.
		for _, limit := range []*int{in.DownloadLimit, in.UploadLimit} {
			if limit != nil && *limit < -2 {
				return nil, errors.New("download_limit and upload_limit must be -2 or greater")
			}
		}
		updateShare := in.RatioLimit != nil || in.SeedingTimeLimit != nil || in.InactiveSeedingTimeLimit != nil
		share := schemas.TaskSetShareLimitSchema{
			RatioLimit:               valueOr(in.RatioLimit, -2),
			SeedingTimeLimit:         valueOr(in.SeedingTimeLimit, -2),
			InactiveSeedingTimeLimit: valueOr(in.InactiveSeedingTimeLimit, -2),
		}
		if updateShare {
			if err := validate(share); err != nil {
				return nil, err
			}
		}

		if in.DownloadLimit != nil {
			if err := workers.SetWorkerTaskDownloadLimit(ctx, in.WorkerID, in.Hash, schemas.TaskSetDownloadLimitSchema{Limit: *in.DownloadLimit}); err != nil {
				return nil, err
			}
		}
		if in.UploadLimit != nil {
			if err := workers.SetWorkerTaskUploadLimit(ctx, in.WorkerID, in.Hash, schemas.TaskSetUploadLimitSchema{Limit: *in.UploadLimit}); err != nil {
				return nil, err
			}
		}
		if updateShare {
			if err := workers.SetWorkerTaskShareLimit(ctx, in.WorkerID, in.Hash, share); err != nil {
				return nil, err
			}
		}
		return ok("limits set")
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "set_file_priority",
		Description: "Set the download priority of files within a torrent (0 skips the file).",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in setFilePriorityInput) (any, error) {
		schema := schemas.TaskSetFilePrioritySchema{Indexes: in.Indexes, Priority: &in.Priority}
		if err := validate(schema); err != nil {
			return nil, err
		}
		if err := workers.SetWorkerTaskFilePriority(ctx, in.WorkerID, in.Hash, schema); err != nil {
			return nil, err
		}
		return ok("file priority set")
	})
}

func filterTorrents(tasks []*entities.Task, in listTorrentsInput) []*entities.Task {
	search := strings.ToLower(strings.TrimSpace(in.Search))
	filtered := make([]*entities.Task, 0, len(tasks))
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if in.State != "" && !strings.EqualFold(task.State, in.State) {
			continue
		}
		if in.Category != "" && task.Category != in.Category {
			continue
		}
		if in.Tag != "" && !slices.Contains(task.Tags, in.Tag) {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(task.Name), search) {
			continue
		}
		if in.HasMetadata != nil && hasMetadata(task.Metadata) != *in.HasMetadata {
			continue
		}
		filtered = append(filtered, task)
	}
	return filtered
}

func summarize(task *entities.Task) torrentSummary {
	summary := torrentSummary{
		WorkerID:      task.WorkerID.String(),
		Hash:          task.Hash,
		Name:          task.Name,
		State:         task.State,
		Category:      task.Category,
		Tags:          task.Tags,
		Size:          task.Size,
		Progress:      task.Progress,
		Ratio:         task.Ratio,
		DownloadSpeed: task.Network.Download.Speed,
		UploadSpeed:   task.Network.Upload.Speed,
		Path:          task.Path,
		AddedAt:       task.CreatedAt,
		HasMetadata:   hasMetadata(task.Metadata),
	}
	// The UI shows the metadata title, or the torrent name without one
	summary.DisplayName = task.Name
	if task.Metadata != nil && task.Metadata.Name != "" {
		summary.DisplayName = task.Metadata.Name
	}
	if summary.HasMetadata {
		summary.Metadata = &metadataSummary{
			Source:     task.Metadata.Source,
			ExternalID: task.Metadata.ExternalID,
			HasImage:   task.Metadata.ImagePath != "",
		}
	}
	return summary
}

func runBulkAction(ctx context.Context, r *registry, schema schemas.BulkTaskActionSchema) (any, error) {
	if err := validate(schema); err != nil {
		return nil, err
	}
	return r.deps.Workers.BulkTaskAction(ctx, schema)
}

func toBulkItems(refs []torrentRef) []schemas.BulkTaskItemSchema {
	items := make([]schemas.BulkTaskItemSchema, len(refs))
	for i, ref := range refs {
		items[i] = schemas.BulkTaskItemSchema{WorkerID: ref.WorkerID, Hash: ref.Hash}
	}
	return items
}

func decodeTorrentFile(encoded string) ([]byte, error) {
	if base64.StdEncoding.DecodedLen(len(encoded)) > maxTorrentFileSize+3 {
		return nil, errors.New("torrent file too large (max 5MB)")
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, errors.New("torrent_file_base64 is not valid base64")
	}
	if len(data) > maxTorrentFileSize {
		return nil, errors.New("torrent file too large (max 5MB)")
	}
	return data, nil
}

func valueOr[T any](value *T, fallback T) T {
	if value == nil {
		return fallback
	}
	return *value
}
