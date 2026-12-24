package mcpserver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/services/cleanup"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxTorrentFileSize = 5 * 1024 * 1024

type torrentRef struct {
	WorkerID string `json:"worker_id" jsonschema:"worker UUID"`
	Hash     string `json:"hash" jsonschema:"torrent info-hash"`
}

type listTorrentsInput struct {
	WorkerID   string   `json:"worker_id,omitempty" jsonschema:"only torrents of this worker"`
	State      string   `json:"state,omitempty" jsonschema:"only torrents in this state (case-insensitive)"`
	States     []string `json:"states,omitempty" jsonschema:"match any of these states (case-insensitive); also applies state if set"`
	Category   string   `json:"category,omitempty" jsonschema:"only torrents in this category"`
	Tag        string   `json:"tag,omitempty" jsonschema:"only torrents carrying this tag"`
	WithoutTag string   `json:"without_tag,omitempty" jsonschema:"only torrents without this exact tag"`
	Untagged   bool     `json:"untagged,omitempty" jsonschema:"true: only torrents with no tags"`
	HasIssue   *bool    `json:"has_issue,omitempty" jsonschema:"true: only torrents the dead torrent detector tagged (issue::stalled, issue::unregistered, issue::missing_files, issue::no_sources); false: only torrents without such a tag"`
	Search     string   `json:"search,omitempty" jsonschema:"case-insensitive substring of the torrent name"`
	SortBy     string   `json:"sort_by,omitempty" jsonschema:"size, ratio, added_at (default), or last_activity"`
	SortOrder  string   `json:"sort_order,omitempty" jsonschema:"asc or desc (default)"`
	// HasMetadata is a pointer so that false filters instead of meaning "unset"
	HasMetadata *bool `json:"has_metadata,omitempty" jsonschema:"true: only torrents with metadata (cover, description or provider entry); false: only torrents without"`
	Limit       int   `json:"limit,omitempty" jsonschema:"page size (default 50, max 500)"`
	Offset      int   `json:"offset,omitempty"`
}

type torrentSummary struct {
	WorkerID         string     `json:"worker_id"`
	Hash             string     `json:"hash"`
	Name             string     `json:"name"`
	DisplayName      string     `json:"display_name"`
	State            string     `json:"state"`
	Category         string     `json:"category,omitempty"`
	Tags             []string   `json:"tags,omitempty"`
	Size             int        `json:"size"`
	Progress         float64    `json:"progress"`
	Ratio            float64    `json:"ratio"`
	DownloadSpeed    int        `json:"download_speed"`
	UploadSpeed      int        `json:"upload_speed"`
	Path             string     `json:"path"`
	AddedAt          time.Time  `json:"added_at"`
	SeedingTime      *int64     `json:"seeding_time"`
	LastActivity     *time.Time `json:"last_activity"`
	LastSeenComplete *time.Time `json:"last_seen_complete"`
	HasMetadata      bool       `json:"has_metadata"`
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
	Directory         string   `json:"directory,omitempty" jsonschema:"save path; when omitted, the first default directory of the Gardarr category named in category (matched ignoring case and surrounding spaces), else qBittorrent decides"`
	Tags              []string `json:"tags,omitempty"`
}

type torrentActionInput struct {
	Action   string         `json:"action" jsonschema:"one of: stop, start, force_resume, force_recheck, force_reannounce, set_category, add_tags, add_tracker, remove_tracker, queue_top, queue_up, queue_down, queue_bottom"`
	Items    []torrentRef   `json:"items,omitempty" jsonschema:"torrents to act on (1-500), possibly across workers; provide this or filter"`
	Filter   *torrentFilter `json:"filter,omitempty" jsonschema:"act on the torrents of one worker that match these list_torrents filters (at most 500); provide this or items"`
	Category *string        `json:"category,omitempty" jsonschema:"required for set_category; empty string removes the category"`
	Tags     []string       `json:"tags,omitempty" jsonschema:"required for add_tags"`
	Trackers []string       `json:"trackers,omitempty" jsonschema:"required for add_tracker and remove_tracker"`
	DryRun   bool           `json:"dry_run,omitempty" jsonschema:"true: change nothing and report the torrents and the effect the action would have"`
}

type deleteTorrentsInput struct {
	Items       []torrentRef   `json:"items,omitempty" jsonschema:"torrents to delete (1-500); provide this or filter"`
	Filter      *torrentFilter `json:"filter,omitempty" jsonschema:"delete the torrents of one worker that match these list_torrents filters (at most 500); provide this or items"`
	DeleteFiles bool           `json:"delete_files,omitempty" jsonschema:"also delete downloaded data from disk"`
	DryRun      bool           `json:"dry_run,omitempty" jsonschema:"true: delete nothing and report the torrents that would be deleted"`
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
// the change, read back from qBittorrent, and the torrent as read afterwards
type tagsSet struct {
	Message string `json:"message"`
	torrentReadBack
	Tags []string `json:"tags"`
}

// torrentReadBack is the state of a torrent read again after a write, or why
// it could not be read. The write itself succeeded either way.
type torrentReadBack struct {
	Torrent   *torrentSummary `json:"torrent,omitempty"`
	ReadError string          `json:"read_error,omitempty"`
}

// writeResult is the result of a single-torrent write: a message plus the
// torrent read back afterwards
type writeResult struct {
	Message string `json:"message"`
	torrentReadBack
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
		Description: "List torrents across workers with optional filters and sorting before pagination. Returns a compact summary per torrent, newest first by default, with the display_name Gardarr shows and a metadata summary when has_metadata is true. Speeds are in bytes per second, size in bytes, progress from 0 to 100, and seeding_time in seconds. Activity timestamps and seeding time can be null.",
	}, func(ctx context.Context, in listTorrentsInput) (any, error) {
		order, err := torrentOrder(in.SortBy, in.SortOrder)
		if err != nil {
			return nil, err
		}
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
		slices.SortStableFunc(filtered, order)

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
		Description: "Get full details of a torrent, including metadata, local and global share limits, seeding activity, and whether a stop can be attributed to a share limit. Speeds are in bytes per second, size and amounts in bytes, seeding time in seconds, and seeding time limits in minutes.",
	}, func(ctx context.Context, in torrentRef) (any, error) {
		task, err := workers.GetWorkerTask(ctx, in.WorkerID, in.Hash)
		if err != nil {
			return nil, err
		}
		return torrentDetails(ctx, workers, in, task), nil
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
		Description: "List the trackers of a torrent ordered by tier, with url, status_label, seeds, peers, leeches, downloads and the tracker's message. Counts of -1 are unknown. Entries with system=true are DHT, PeX and LSD, not trackers.",
	}, func(ctx context.Context, in torrentRef) (any, error) {
		trackers, err := workers.ListWorkerTaskTrackers(ctx, in.WorkerID, in.Hash)
		if err != nil {
			return nil, err
		}
		return map[string]any{"trackers": mappers.ToTaskTrackersResponse(trackers)}, nil
	})

	registerTrackerTools(r)
	registerTrackerHealthTools(r)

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
		Name: "torrent_action",
		Description: "Apply one action to many torrents at once: listed items, possibly across workers, or the torrents of one worker " +
			"that match a filter with the list_torrents criteria (for example add_tags to category X without tag Y). dry_run=true " +
			"changes nothing and reports each torrent with the effect it would get. Otherwise the torrents are read back afterwards " +
			"and results gives each one's status (succeeded, sent when the effect cannot be seen yet, failed, not_found), reason and " +
			"observed state. Use delete_torrents to delete.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in torrentActionInput) (any, error) {
		if in.Action == "delete" {
			return nil, errors.New("use the delete_torrents tool to delete torrents")
		}
		return runTorrentBulk(ctx, workers, bulkRequest{
			schema: schemas.BulkTaskActionSchema{
				Action:   in.Action,
				Category: in.Category,
				Tags:     in.Tags,
				Trackers: in.Trackers,
			},
			items:  in.Items,
			filter: in.Filter,
			dryRun: in.DryRun,
		})
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name: "delete_torrents",
		Description: "Delete listed torrents, or the torrents of one worker that match a filter with the list_torrents criteria. " +
			"Set delete_files to also remove downloaded data from disk. dry_run=true deletes nothing and reports the worker, hash, " +
			"name and effect of each torrent that would be deleted. Results are checked by listing the worker again.",
		Annotations: destructive(),
	}, func(ctx context.Context, in deleteTorrentsInput) (any, error) {
		return runTorrentBulk(ctx, workers, bulkRequest{
			schema: schemas.BulkTaskActionSchema{Action: "delete", Purge: in.DeleteFiles},
			items:  in.Items,
			filter: in.Filter,
			dryRun: in.DryRun,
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
		Description: "Rename a torrent. Returns the torrent read back afterwards, with the name qBittorrent now reports.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in renameTorrentInput) (any, error) {
		schema := schemas.TaskRenameSchema{NewName: in.NewName}
		if err := validate(schema); err != nil {
			return nil, err
		}
		if err := workers.RenameWorkerTask(ctx, in.WorkerID, in.Hash, schema); err != nil {
			return nil, err
		}
		return writeResult{Message: "torrent renamed", torrentReadBack: readTorrent(ctx, workers, in.torrentRef)}, nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "set_torrent_tags",
		Description: "Replace the complete tag set of a torrent. Returns the tags the torrent has afterwards, read back from qBittorrent, and the torrent's state; the call fails if the tags do not match the request. Use torrent_action add_tags to only add tags.",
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
		return tagsSet{Message: "tags set", Tags: applied, torrentReadBack: readTorrent(ctx, workers, in.torrentRef)}, nil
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
		if len(in.States) > 0 && !slices.ContainsFunc(in.States, func(state string) bool {
			return strings.EqualFold(task.State, state)
		}) {
			continue
		}
		if in.Category != "" && task.Category != in.Category {
			continue
		}
		if in.Tag != "" && !slices.Contains(task.Tags, in.Tag) {
			continue
		}
		if in.WithoutTag != "" && slices.Contains(task.Tags, in.WithoutTag) {
			continue
		}
		if in.Untagged && len(task.Tags) > 0 {
			continue
		}
		if in.HasIssue != nil && hasIssueTag(task.Tags) != *in.HasIssue {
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

func hasIssueTag(tags []string) bool {
	return slices.ContainsFunc(tags, func(tag string) bool { return strings.HasPrefix(tag, cleanup.IssueTagPrefix) })
}

func torrentOrder(field, direction string) (func(a, b *entities.Task) int, error) {
	var compare func(a, b *entities.Task) int
	switch field {
	case "", "added_at":
		compare = func(a, b *entities.Task) int { return a.CreatedAt.Compare(b.CreatedAt) }
	case "size":
		compare = func(a, b *entities.Task) int { return cmp.Compare(a.Size, b.Size) }
	case "ratio":
		compare = func(a, b *entities.Task) int { return cmp.Compare(sortableRatio(a.Ratio), sortableRatio(b.Ratio)) }
	case "last_activity":
		compare = func(a, b *entities.Task) int {
			if a.LastActivity == nil || b.LastActivity == nil {
				return 0
			}
			return a.LastActivity.Compare(*b.LastActivity)
		}
	default:
		return nil, errors.New("sort_by must be size, ratio, added_at, or last_activity")
	}
	if direction != "" && direction != "asc" && direction != "desc" {
		return nil, errors.New("sort_order must be asc or desc")
	}
	return func(a, b *entities.Task) int {
		if field == "last_activity" {
			// Keep unknown timestamps last in both directions.
			switch {
			case a.LastActivity == nil && b.LastActivity != nil:
				return 1
			case a.LastActivity != nil && b.LastActivity == nil:
				return -1
			}
		}
		order := compare(a, b)
		if direction != "asc" {
			order = -order
		}
		if order != 0 {
			return order
		}
		if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Hash, b.Hash); order != 0 {
			return order
		}
		return bytes.Compare(a.WorkerID[:], b.WorkerID[:])
	}, nil
}

func sortableRatio(ratio float64) float64 {
	if ratio == -1 {
		return math.Inf(1)
	}
	return ratio
}

func summarize(task *entities.Task) torrentSummary {
	summary := torrentSummary{
		WorkerID:         task.WorkerID.String(),
		Hash:             task.Hash,
		Name:             task.Name,
		State:            task.State,
		Category:         task.Category,
		Tags:             task.Tags,
		Size:             task.Size,
		Progress:         task.Progress,
		Ratio:            task.Ratio,
		DownloadSpeed:    task.Network.Download.Speed,
		UploadSpeed:      task.Network.Upload.Speed,
		Path:             task.Path,
		AddedAt:          task.CreatedAt,
		SeedingTime:      task.SeedingTime,
		LastActivity:     task.LastActivity,
		LastSeenComplete: task.LastSeenComplete,
		HasMetadata:      hasMetadata(task.Metadata),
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

// readTorrent reads a torrent again after a write
func readTorrent(ctx context.Context, workers *workermanager.Service, ref torrentRef) torrentReadBack {
	task, err := workers.GetWorkerTask(ctx, ref.WorkerID, ref.Hash)
	if err != nil {
		return torrentReadBack{ReadError: err.Error()}
	}
	summary := summarize(task)
	return torrentReadBack{Torrent: &summary}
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
