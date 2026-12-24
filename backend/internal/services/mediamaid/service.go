// Package mediamaid hands completed torrents to Media Maid
// (https://github.com/jfxdev/media-maid), which hardlinks them into a properly
// named media library. The integration is optional, off by default, and a
// failure never blocks anything: it is logged as a warning and recorded as a
// media_maid.failed event.
package mediamaid

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	mediamaidrepo "github.com/jfxdev/gardarr/internal/repository/media_maid"
	taskmetadatarepo "github.com/jfxdev/gardarr/internal/repository/task_metadata"
	cryptoService "github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/pkg/logger"
)

const queueSize = 100

// TaskFiles lists a torrent's files, as the worker manager does.
type TaskFiles interface {
	ListWorkerTaskFiles(ctx context.Context, workerID, taskID string) ([]*entities.TaskFile, error)
}

// EventRecorder persists and broadcasts an application event.
type EventRecorder interface {
	Record(ctx context.Context, event *entities.Event) error
}

// Service listens for completed torrents and sends them to Media Maid.
type Service struct {
	repo      *mediamaidrepo.Repository
	metadata  *taskmetadatarepo.Repository
	crypto    *cryptoService.CryptoService
	workers   TaskFiles
	events    EventRecorder
	eventChan <-chan *entities.Event
	jobs      chan *entities.Event
}

func NewService(eventChan <-chan *entities.Event, db *database.Database, crypto *cryptoService.CryptoService, workers TaskFiles, events EventRecorder) *Service {
	return &Service{
		repo:      mediamaidrepo.NewRepository(db),
		metadata:  taskmetadatarepo.NewRepository(db),
		crypto:    crypto,
		workers:   workers,
		events:    events,
		eventChan: eventChan,
		jobs:      make(chan *entities.Event, queueSize),
	}
}

// Start consumes events until ctx ends. Delivery runs on its own goroutine so
// a slow Media Maid never stalls the event subscription.
func (s *Service) Start(ctx context.Context) {
	go func() {
		for {
			select {
			case event, ok := <-s.eventChan:
				if !ok {
					return
				}
				if event == nil || event.Type != constants.EventTypeTorrentCompleted {
					continue
				}
				s.enqueue(ctx, event)
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		for {
			select {
			case event := <-s.jobs:
				s.handleCompleted(ctx, event)
			case <-ctx.Done():
				return
			}
		}
	}()
}

// enqueue hands a completion to the delivery goroutine without blocking.
func (s *Service) enqueue(ctx context.Context, event *entities.Event) {
	select {
	case s.jobs <- event:
	default:
		// Off this goroutine: a slow database must not stall the subscription,
		// whose buffer would then overflow and drop later completions.
		logger.Warn("media maid: queue full", "service", "mediamaid", "task_hash", event.TaskHash)
		go s.rejectCompleted(ctx, event)
	}
}

// rejectCompleted records a failure for a completion the queue could not take.
// Completions are broadcast once and never replayed, so silently dropping one
// would leave a mapped torrent with no outcome at all.
func (s *Service) rejectCompleted(ctx context.Context, event *entities.Event) {
	cfg, err := s.repo.Get(ctx)
	if err != nil {
		logger.Warn("media maid: load settings failed", "service", "mediamaid", "error", err.Error())
		return
	}
	if !cfg.Enabled {
		return
	}
	kind := kindForCategory(cfg.CategoryKinds, metadataString(event, "category"))
	if kind == "" {
		return
	}
	s.record(ctx, event, kind, outcome{err: errors.New("Media Maid queue is full")})
}

// handleCompleted sends one completed torrent. Anything that is not a
// configured, mapped torrent is ignored silently.
func (s *Service) handleCompleted(ctx context.Context, event *entities.Event) {
	cfg, err := s.repo.Get(ctx)
	if err != nil {
		logger.Warn("media maid: load settings failed", "service", "mediamaid", "error", err.Error())
		return
	}
	if !cfg.Enabled {
		return
	}
	category := metadataString(event, "category")
	kind := kindForCategory(cfg.CategoryKinds, category)
	if kind == "" {
		return
	}

	outcome := s.organize(ctx, cfg, event, kind)
	s.record(ctx, event, kind, outcome)
}

type outcome struct {
	path    string
	request *organizeRequest
	results []OrganizeResult
	err     error
}

func (s *Service) organize(ctx context.Context, cfg *entities.MediaMaidConfig, event *entities.Event, kind string) outcome {
	c, err := s.clientFor(cfg)
	if err != nil {
		return outcome{err: err}
	}
	contentPath, err := s.contentPath(ctx, event)
	if err != nil {
		return outcome{err: err}
	}
	mapped := mapPath(cfg.PathMappings, contentPath)

	meta, err := s.metadata.GetByTaskHash(ctx, event.TaskHash)
	if err != nil {
		logger.Debug("media maid: metadata lookup failed", "service", "mediamaid", "error", err.Error())
		meta = nil
	}
	req := buildRequest(mapped, kind, meta)

	results, err := c.Organize(ctx, req)
	return outcome{path: mapped, request: &req, results: results, err: err}
}

// contentPath is where qBittorrent keeps the torrent's content: the save path
// joined with the single top-level file or folder of the torrent.
func (s *Service) contentPath(ctx context.Context, event *entities.Event) (string, error) {
	savePath := metadataString(event, "directory")
	if savePath == "" {
		return "", errors.New("torrent has no save path")
	}
	files, err := s.workers.ListWorkerTaskFiles(ctx, event.WorkerID.String(), event.TaskHash)
	if err != nil {
		return "", fmt.Errorf("list torrent files: %w", err)
	}
	return resolveContentPath(savePath, files)
}

func resolveContentPath(savePath string, files []*entities.TaskFile) (string, error) {
	var root string
	for i, file := range files {
		name := strings.TrimPrefix(strings.ReplaceAll(file.Name, "\\", "/"), "/")
		first, _, _ := strings.Cut(name, "/")
		if first == "" {
			return "", errors.New("torrent has an unreadable file name")
		}
		if i == 0 {
			root = first
		} else if first != root {
			root = ""
			break
		}
	}
	// Several files directly in the save path have no folder of their own;
	// sending the save path would organize every other download in it.
	if root == "" {
		return "", errors.New("torrent has no single top-level file or folder")
	}
	return joinPath(savePath, root), nil
}

// buildRequest chooses between a manual identification and an automatic run.
// Media Maid refuses both at once, so when Gardarr knows the title the request
// is explicit, and otherwise Media Maid identifies it as its watcher would.
func buildRequest(contentPath, kind string, meta *models.TaskMetadata) organizeRequest {
	req := organizeRequest{Path: contentPath}
	if meta != nil {
		if meta.Source == "tmdb" {
			req.TMDBID = tmdbIDForKind(meta.ExternalID, kind)
		}
		req.Title = strings.TrimSpace(meta.Name)
		req.Year = releaseYear(meta.ReleaseDate)
		if len([]rune(req.Title)) > 200 || strings.IndexFunc(req.Title, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			req.Title = ""
		}
	}
	if req.TMDBID == 0 && req.Title == "" {
		return organizeRequest{Path: contentPath, Automatic: true}
	}
	req.Kind = kind
	return req
}

// tmdbIDForKind reads "movie:603" / "tv:1399" and returns the numeric id only
// when its media type matches the kind the category maps to.
func tmdbIDForKind(externalID, kind string) int {
	mediaType, rawID, ok := strings.Cut(externalID, ":")
	if !ok {
		return 0
	}
	switch {
	case mediaType == "movie" && kind == entities.MediaMaidKindMovie:
	case mediaType == "tv" && kind == entities.MediaMaidKindEpisode:
	default:
		return 0
	}
	id, err := strconv.Atoi(rawID)
	if err != nil || id < 1 || id > 1<<30 {
		return 0
	}
	return id
}

func releaseYear(releaseDate string) int {
	if len(releaseDate) < 4 {
		return 0
	}
	year, err := strconv.Atoi(releaseDate[:4])
	if err != nil || year < 1870 || year > 2100 {
		return 0
	}
	return year
}

func kindForCategory(mappings []entities.MediaMaidCategoryKind, category string) string {
	category = strings.TrimSpace(category)
	if category == "" {
		return ""
	}
	for _, mapping := range mappings {
		if strings.EqualFold(mapping.Category, category) {
			return mapping.Kind
		}
	}
	return ""
}

// mapPath rewrites the longest matching worker prefix. Paths that match no
// mapping are sent unchanged (the usual case when both mount downloads alike).
func mapPath(mappings []entities.MediaMaidPathMapping, p string) string {
	p = cleanPath(p)
	best, bestLen := "", -1
	for _, mapping := range mappings {
		from := strings.TrimRight(cleanPath(mapping.From), "/")
		if p != from && !strings.HasPrefix(p, from+"/") {
			continue
		}
		if len(from) > bestLen {
			best, bestLen = joinPath(mapping.To, strings.TrimPrefix(p, from)), len(from)
		}
	}
	if bestLen < 0 {
		return p
	}
	return best
}

func cleanPath(p string) string {
	return path.Clean(strings.ReplaceAll(p, "\\", "/"))
}

func joinPath(base, rest string) string {
	return strings.TrimRight(strings.ReplaceAll(base, "\\", "/"), "/") + "/" + strings.TrimLeft(rest, "/")
}

// summarize turns Media Maid's per-file results into an event outcome. Files
// that could not be placed (error, conflict, skipped) make the whole send a
// failure, so the user sees a warning and can act on the pending list there.
func summarize(results []OrganizeResult) (status string, problem string) {
	status = "organized"
	for _, result := range results {
		switch result.Status {
		case "error", "conflict", "skipped":
			detail := result.Status
			if result.Reason != "" {
				detail += ": " + result.Reason
			} else if result.Error != "" {
				detail += ": " + result.Error
			}
			return result.Status, detail
		}
	}
	if len(results) == 0 {
		return "no_results", "Media Maid reported no files"
	}
	return status, ""
}

func (s *Service) record(ctx context.Context, event *entities.Event, kind string, out outcome) {
	meta := map[string]interface{}{
		"name":     metadataString(event, "name"),
		"hash":     event.TaskHash,
		"category": metadataString(event, "category"),
		"kind":     kind,
	}
	eventType := constants.EventTypeMediaMaidOrganized
	var newValue string

	if out.path != "" {
		meta["path"] = out.path
	}
	if out.request != nil {
		meta["automatic"] = out.request.Automatic
		if out.request.TMDBID != 0 {
			meta["tmdb_id"] = out.request.TMDBID
		}
	}
	if len(out.results) > 0 {
		items := make([]map[string]string, 0, len(out.results))
		for _, result := range out.results {
			item := map[string]string{"status": result.Status}
			if result.Reason != "" {
				item["reason"] = result.Reason
			}
			items = append(items, item)
		}
		meta["results"] = items
	}

	var failure string
	if out.err != nil {
		failure = out.err.Error()
		newValue = "failed"
	} else {
		status, problem := summarize(out.results)
		newValue = status
		failure = problem
	}
	if failure != "" {
		eventType = constants.EventTypeMediaMaidFailed
		meta["error"] = failure
		logger.Warn("media maid: could not organize completed torrent",
			"service", "mediamaid",
			"task_hash", event.TaskHash,
			"task_name", metadataString(event, "name"),
			"error", failure,
		)
	}

	err := s.events.Record(ctx, &entities.Event{
		UUID:      uuid.New(),
		WorkerID:  event.WorkerID,
		Type:      eventType,
		TaskHash:  event.TaskHash,
		NewValue:  newValue,
		Metadata:  meta,
		CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		logger.Warn("media maid: record event failed", "service", "mediamaid", "error", err.Error())
	}
}

func metadataString(event *entities.Event, key string) string {
	if event == nil || event.Metadata == nil {
		return ""
	}
	value, _ := event.Metadata[key].(string)
	return value
}
