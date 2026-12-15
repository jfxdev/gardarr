package torrentmigration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/jfxdev/gardarr/pkg/logger"
	"gorm.io/gorm"
)

// WorkerDirectory resolves workers and their Web UI connections
type WorkerDirectory interface {
	GetWorkerConnection(ctx context.Context, id string) (*entities.Worker, *entities.WorkerConnection, error)
	ListWorkersBasic() ([]*entities.Worker, error)
}

// errUserCanceled is the cause a job's context carries when a user cancels it,
// as opposed to the service shutting down
var errUserCanceled = errors.New("canceled by user")

// Service creates, runs and tracks torrent migrations
type Service struct {
	db      *gorm.DB
	workers WorkerDirectory

	pollInterval   time.Duration
	errorGrace     time.Duration
	appearTimeout  time.Duration
	removalTimeout time.Duration
	// stallUnit is what stall_timeout_minutes counts; tests shrink it
	stallUnit time.Duration
	now       func() time.Time

	mu      sync.Mutex
	baseCtx context.Context
	active  map[string]*job // by lowercase hash
	wg      sync.WaitGroup
}

type job struct {
	id     uuid.UUID
	cancel context.CancelCauseFunc
	done   chan struct{}
	// deleteDestinationData is the cancel request's choice for the rollback
	deleteDestinationData bool
	// rerun asks for another run once this one returns: a resume or a cancel
	// arrived while the run was ending
	rerun bool
}

// NewService creates the service. Call Start to resume migrations left
// running by a previous process.
func NewService(db *database.Database, workers WorkerDirectory) *Service {
	return &Service{
		db:             db.DB,
		workers:        workers,
		pollInterval:   defaultPollInterval,
		errorGrace:     defaultErrorGrace,
		appearTimeout:  defaultAppearTimeout,
		removalTimeout: defaultRemovalTimeout,
		stallUnit:      time.Minute,
		now:            func() time.Time { return time.Now().UTC() },
		baseCtx:        context.Background(),
		active:         map[string]*job{},
	}
}

// Start makes ctx the parent of every migration run, so canceling it stops
// them without changing their status, and resumes migrations that were
// running or being canceled when the process last stopped.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	s.baseCtx = ctx
	s.mu.Unlock()

	var pending []models.TorrentMigration
	if err := s.db.Where("status IN ?", []string{StatusRunning, StatusCanceling}).Find(&pending).Error; err != nil {
		logger.Error("failed to load pending torrent migrations", "error", err)
		return
	}
	for i := range pending {
		m := pending[i]
		s.mu.Lock()
		s.launchLocked(&m, false)
		s.mu.Unlock()
		logger.Info("resuming torrent migration", "migration", m.UUID, "phase", m.Phase, "status", m.Status)
	}
}

// Wait blocks until every running migration goroutine has returned
func (s *Service) Wait() {
	s.wg.Wait()
}

// Migrate starts a migration, or with DryRun only reports what it would do.
// A request matching a migration already running returns that migration.
func (s *Service) Migrate(ctx context.Context, req Request) (any, error) {
	hash, opts, err := validateRequest(req)
	if err != nil {
		return nil, err
	}
	src, err := s.connect(ctx, req.SourceWorkerID)
	if err != nil {
		return nil, err
	}
	dst, err := s.connect(ctx, req.DestinationWorkerID)
	if err != nil {
		return nil, err
	}
	if src.worker.UUID == dst.worker.UUID {
		return nil, fmt.Errorf("%w: source and destination must be different workers", apierrors.ErrInvalidInput)
	}

	if req.DryRun {
		return s.plan(ctx, src, dst, hash, opts)
	}

	// Resolve the hash qBittorrent uses for the torrent, so a v1 or v2 hash
	// of the same torrent cannot start two migrations
	t, err := src.api.torrent(ctx, hash)
	if err != nil {
		return nil, fmt.Errorf("source worker: %w", err)
	}
	if t == nil {
		return nil, failure(CodeSourceNotFound, "the source worker has no torrent with this hash")
	}
	hash = strings.ToLower(t.Hash)

	s.mu.Lock()
	defer s.mu.Unlock()

	var active []models.TorrentMigration
	if err := s.db.Where("LOWER(hash) = ? AND status IN ?", hash, []string{StatusRunning, StatusCanceling}).Limit(1).Find(&active).Error; err != nil {
		return nil, err
	}
	if len(active) > 0 {
		existing := &active[0]
		if existing.SourceWorkerUUID == src.worker.UUID && existing.DestinationWorkerUUID == dst.worker.UUID && existing.Status == StatusRunning {
			view := s.single(existing)
			view.Reused = true
			return view, nil
		}
		return nil, fmt.Errorf("%w: migration %s", ErrMigrationConflict, existing.UUID)
	}

	encoded, err := json.Marshal(opts)
	if err != nil {
		return nil, err
	}
	now := s.now()
	m := &models.TorrentMigration{
		SourceWorkerUUID:      src.worker.UUID,
		DestinationWorkerUUID: dst.worker.UUID,
		Hash:                  hash,
		Status:                StatusRunning,
		Phase:                 PhasePreflight,
		Options:               string(encoded),
		PreexistingBytes:      -1,
		RequestedBy:           req.RequestedBy,
		Message:               "queued",
		StartedAt:             now,
		LastProgressAt:        &now,
	}
	if err := s.db.Create(m).Error; err != nil {
		return nil, err
	}
	s.launchLocked(m, false)
	return s.single(m), nil
}

// Get returns one migration
func (s *Service) Get(id string) (*Migration, error) {
	m, err := s.load(id)
	if err != nil {
		return nil, err
	}
	return s.single(m), nil
}

// List returns migrations, newest first
func (s *Service) List(filter ListFilter) ([]*Migration, error) {
	query := s.db.Model(&models.TorrentMigration{}).Order("created_at DESC")
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.WorkerID != "" {
		id, err := uuid.Parse(filter.WorkerID)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", apierrors.ErrInvalidUUID, err)
		}
		query = query.Where("source_worker_uuid = ? OR destination_worker_uuid = ?", id, id)
	}
	if filter.Hash != "" {
		query = query.Where("LOWER(hash) = ?", strings.ToLower(filter.Hash))
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = recentMigrationsListSize
	}
	limit = min(limit, 500)
	var rows []models.TorrentMigration
	if err := query.Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	ptrs := make([]*models.TorrentMigration, len(rows))
	for i := range rows {
		ptrs[i] = &rows[i]
	}
	return s.views(ptrs...), nil
}

// Cancel stops a migration before the source is touched and removes from the
// destination the torrent the migration added. Its files are deleted only
// when deleteDestinationData is set and the destination had none of the data
// before the migration started; otherwise they stay on disk.
func (s *Service) Cancel(ctx context.Context, id string, deleteDestinationData bool) (*Migration, error) {
	m, err := s.load(id)
	if err != nil {
		return nil, err
	}
	if !cancelable(m) {
		return nil, ErrNotCancelable
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	result := s.db.Model(&models.TorrentMigration{}).
		Where("uuid = ? AND status IN ? AND phase NOT IN ?", m.UUID, []string{StatusRunning, StatusFailed, StatusCanceling}, []string{PhaseRemovingSource, PhaseDone}).
		Updates(map[string]any{"status": StatusCanceling, "message": "canceling", "updated_at": s.now()})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrNotCancelable
	}
	if running, ok := s.active[strings.ToLower(m.Hash)]; ok && running.id == m.UUID {
		running.deleteDestinationData = deleteDestinationData
		running.rerun = true
		running.cancel(errUserCanceled)
	} else {
		m.Status = StatusCanceling
		s.launchLocked(m, deleteDestinationData)
	}
	m, err = s.load(id)
	if err != nil {
		return nil, err
	}
	return s.single(m), nil
}

// Resume restarts a failed migration from the phase it stopped in
func (s *Service) Resume(ctx context.Context, id string) (*Migration, error) {
	m, err := s.load(id)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if running, ok := s.active[strings.ToLower(m.Hash)]; ok && running.id != m.UUID {
		return nil, fmt.Errorf("%w: migration %s", ErrMigrationConflict, running.id)
	}
	var other int64
	if err := s.db.Model(&models.TorrentMigration{}).
		Where("LOWER(hash) = ? AND uuid <> ? AND status IN ?", strings.ToLower(m.Hash), m.UUID, []string{StatusRunning, StatusCanceling}).
		Count(&other).Error; err != nil {
		return nil, err
	}
	if other > 0 {
		return nil, ErrMigrationConflict
	}
	now := s.now()
	result := s.db.Model(&models.TorrentMigration{}).Where("uuid = ? AND status = ?", m.UUID, StatusFailed).
		Updates(map[string]any{"status": StatusRunning, "error_code": "", "error": "", "message": "resuming", "last_progress_at": now, "finished_at": nil, "updated_at": now})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrNotResumable
	}
	if m, err = s.load(id); err != nil {
		return nil, err
	}
	if running, ok := s.active[strings.ToLower(m.Hash)]; ok && running.id == m.UUID {
		// The failed run is still returning; it starts again when it has
		running.rerun = true
	} else {
		s.launchLocked(m, false)
	}
	return s.single(m), nil
}

// launchLocked starts the goroutine that drives m. s.mu must be held.
func (s *Service) launchLocked(m *models.TorrentMigration, deleteDestinationData bool) {
	key := strings.ToLower(m.Hash)
	if _, ok := s.active[key]; ok {
		return
	}
	ctx, cancel := context.WithCancelCause(s.baseCtx)
	j := &job{id: m.UUID, cancel: cancel, done: make(chan struct{}), deleteDestinationData: deleteDestinationData}
	s.active[key] = j
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer close(j.done)
		defer func() {
			cancel(nil)
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.active[key] == j {
				delete(s.active, key)
			}
			if j.rerun && s.baseCtx.Err() == nil {
				if again, err := s.load(j.id.String()); err == nil {
					s.launchLocked(again, j.deleteDestinationData)
				}
			}
		}()
		s.run(ctx, j)
	}()
}

func (s *Service) load(id string) (*models.TorrentMigration, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", apierrors.ErrInvalidUUID, err)
	}
	var m models.TorrentMigration
	if err := s.db.Where("uuid = ?", uid).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMigrationNotFound
		}
		return nil, err
	}
	return &m, nil
}

type workerClient struct {
	worker *entities.Worker
	api    *apiClient
}

func (s *Service) connect(ctx context.Context, id string) (*workerClient, error) {
	worker, conn, err := s.workers.GetWorkerConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	api, err := newAPIClient(conn)
	if err != nil {
		return nil, err
	}
	return &workerClient{worker: worker, api: api}, nil
}

func validateRequest(req Request) (string, options, error) {
	hash := strings.ToLower(strings.TrimSpace(req.Hash))
	if !isInfoHash(hash) {
		return "", options{}, fmt.Errorf("%w: hash must be a 40 or 64 character hex info-hash", apierrors.ErrInvalidInput)
	}
	if req.DeleteSourceData == nil {
		return "", options{}, fmt.Errorf("%w: delete_source_data is required: true removes the source's files after the destination is verified, false keeps them", apierrors.ErrInvalidInput)
	}
	if req.StallTimeoutMinutes < 0 || req.StallTimeoutMinutes > maxStallTimeoutMinutes {
		return "", options{}, fmt.Errorf("%w: stall_timeout_minutes must be between 1 and %d (0 uses the default)", apierrors.ErrInvalidInput, maxStallTimeoutMinutes)
	}
	if len(req.SavePath) > 4096 {
		return "", options{}, fmt.Errorf("%w: save_path is too long", apierrors.ErrInvalidInput)
	}
	if len(req.SourcePeers) > 10 {
		return "", options{}, fmt.Errorf("%w: at most 10 source_peers", apierrors.ErrInvalidInput)
	}
	for _, peer := range req.SourcePeers {
		if !validPeer(peer) {
			return "", options{}, fmt.Errorf("%w: source peer %q must be host:port", apierrors.ErrInvalidInput, peer)
		}
	}
	stall := req.StallTimeoutMinutes
	if stall == 0 {
		stall = int(defaultStallTimeout / time.Minute)
	}
	return hash, options{
		DeleteSourceData:    *req.DeleteSourceData,
		SavePath:            strings.TrimSpace(req.SavePath),
		SourcePeers:         req.SourcePeers,
		AdoptExisting:       req.AdoptExisting,
		AllowExistingData:   req.AllowExistingData,
		StallTimeoutMinutes: stall,
	}, nil
}

func isInfoHash(hash string) bool {
	if len(hash) != 40 && len(hash) != 64 {
		return false
	}
	for _, r := range hash {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func validPeer(peer string) bool {
	host, port, err := net.SplitHostPort(peer)
	if err != nil || host == "" || strings.ContainsAny(host, " |") {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n < 65536
}

func cancelable(m *models.TorrentMigration) bool {
	switch m.Status {
	case StatusRunning, StatusFailed, StatusCanceling:
		return m.Phase != PhaseRemovingSource && m.Phase != PhaseDone
	}
	return false
}

func (s *Service) view(m *models.TorrentMigration) *Migration {
	var opts options
	_ = json.Unmarshal([]byte(m.Options), &opts)
	var warnings []string
	_ = json.Unmarshal([]byte(m.Warnings), &warnings)

	view := &Migration{
		ID:                 m.UUID.String(),
		Status:             m.Status,
		Phase:              m.Phase,
		Name:               m.Name,
		Source:             Endpoint{WorkerID: m.SourceWorkerUUID.String(), Hash: m.Hash},
		Destination:        Endpoint{WorkerID: m.DestinationWorkerUUID.String(), Hash: m.Hash},
		Progress:           m.Progress,
		WantedBytes:        m.WantedBytes,
		CompletedBytes:     m.CompletedBytes,
		DownloadSpeed:      m.DownloadSpeed,
		ETASeconds:         m.ETASeconds,
		Seeds:              m.Seeds,
		VerifyAttempts:     m.VerifyAttempts,
		DestinationCreated: m.DestinationCreated,
		DeleteSourceData:   opts.DeleteSourceData,
		SavePath:           opts.SavePath,
		Message:            m.Message,
		Warnings:           warnings,
		ErrorCode:          m.ErrorCode,
		Error:              m.Error,
		Resumable:          m.Status == StatusFailed,
		Cancelable:         cancelable(m),
		RequestedBy:        m.RequestedBy,
		StartedAt:          m.StartedAt,
		UpdatedAt:          m.UpdatedAt,
		LastProgressAt:     m.LastProgressAt,
		FinishedAt:         m.FinishedAt,
	}
	if m.PreexistingBytes >= 0 {
		preexisting := m.PreexistingBytes
		view.PreexistingBytes = &preexisting
	}
	return view
}

// views renders migrations with their workers' names
func (s *Service) views(rows ...*models.TorrentMigration) []*Migration {
	names := map[uuid.UUID]string{}
	if workers, err := s.workers.ListWorkersBasic(); err == nil {
		for _, worker := range workers {
			names[worker.UUID] = worker.Name
		}
	}
	views := make([]*Migration, len(rows))
	for i, m := range rows {
		views[i] = s.view(m)
		views[i].Source.WorkerName = names[m.SourceWorkerUUID]
		views[i].Destination.WorkerName = names[m.DestinationWorkerUUID]
	}
	return views
}

func (s *Service) single(m *models.TorrentMigration) *Migration {
	return s.views(m)[0]
}
