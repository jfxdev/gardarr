// Package gluetun keeps a worker's qBittorrent listen port in step with the
// port forwarded by the Gluetun VPN container it runs behind.
package gluetun

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	gluetunrepo "github.com/jfxdev/gardarr/internal/repository/gluetun"
	"github.com/jfxdev/gardarr/pkg/env"
	pkgerrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/jfxdev/gardarr/pkg/logger"
)

const (
	defaultInterval = time.Minute
	// requestTimeout bounds every call to a Gluetun control server.
	requestTimeout = 10 * time.Second
	// maxFieldLength matches the encrypted column sizes with room for the
	// ciphertext overhead.
	maxFieldLength = 200
)

var (
	// ErrNotConfigured means the worker has no Gluetun control server set up.
	ErrNotConfigured = errors.New("this worker has no gluetun control server configured")
	// ErrSyncFailed wraps why a sync did not change the port. The qBittorrent
	// port is left as it was.
	ErrSyncFailed = errors.New("gluetun port sync failed")
)

type configStore interface {
	Get(context.Context, uuid.UUID) (*entities.GluetunConfig, error)
	ListEnabled(context.Context) ([]*entities.GluetunConfig, error)
	Save(context.Context, entities.GluetunConfig) error
	Delete(context.Context, uuid.UUID) error
	RecordSync(context.Context, uuid.UUID, entities.GluetunSyncState) error
}

type workerService interface {
	ListWorkersBasic() ([]*entities.Worker, error)
	GetWorkerListenState(context.Context, *entities.Worker) (*entities.WorkerListenState, error)
	SetWorkerListenPort(context.Context, *entities.Worker, int) error
}

type eventRecorder interface {
	Record(context.Context, *entities.Event) error
}

// Service reads the forwarded port from each configured Gluetun control
// server and applies it as the worker's qBittorrent listen port.
type Service struct {
	store    configStore
	workers  workerService
	events   eventRecorder
	client   *controlClient
	interval time.Duration

	mu     sync.Mutex
	locks  map[uuid.UUID]*sync.Mutex
	warned map[uuid.UUID]string
}

func NewService(store *gluetunrepo.Repository, workers workerService, events eventRecorder) *Service {
	interval := env.Get("GLUETUN_SYNC_INTERVAL").Default("1m").ValueDuration()
	if interval <= 0 {
		interval = defaultInterval
	}
	return newService(store, workers, events, &http.Client{Timeout: requestTimeout}, interval)
}

func newService(store configStore, workers workerService, events eventRecorder, client *http.Client, interval time.Duration) *Service {
	return &Service{
		store:    store,
		workers:  workers,
		events:   events,
		client:   newControlClient(client),
		interval: interval,
		locks:    make(map[uuid.UUID]*sync.Mutex),
		warned:   make(map[uuid.UUID]string),
	}
}

// Start syncs every enabled worker now and then on every interval until ctx
// ends.
func (s *Service) Start(ctx context.Context) {
	go func() {
		s.syncAll(ctx)
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.syncAll(ctx)
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (s *Service) lockFor(id uuid.UUID) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locks[id] == nil {
		s.locks[id] = &sync.Mutex{}
	}
	return s.locks[id]
}

func (s *Service) syncAll(ctx context.Context) {
	configs, err := s.store.ListEnabled(ctx)
	if err != nil {
		logger.Warn("gluetun sync: listing configurations failed", "error", err.Error())
		return
	}
	if len(configs) == 0 {
		return
	}
	workers, err := s.workers.ListWorkersBasic()
	if err != nil {
		logger.Warn("gluetun sync: listing workers failed", "error", err.Error())
		return
	}
	byID := make(map[uuid.UUID]*entities.Worker, len(workers))
	for _, worker := range workers {
		byID[worker.UUID] = worker
	}
	var wg sync.WaitGroup
	for _, config := range configs {
		worker := byID[config.WorkerUUID]
		if worker == nil {
			continue
		}
		wg.Add(1)
		go func(worker *entities.Worker, id uuid.UUID) {
			defer wg.Done()
			s.syncEnabled(ctx, worker, id)
		}(worker, config.WorkerUUID)
	}
	wg.Wait()
}

// syncEnabled runs one background sync. The configuration is read again
// under the worker's lock, so a change made while the tick was starting is
// honoured.
func (s *Service) syncEnabled(ctx context.Context, worker *entities.Worker, id uuid.UUID) {
	lock := s.lockFor(id)
	lock.Lock()
	defer lock.Unlock()
	config, err := s.store.Get(ctx, id)
	if err != nil || !config.Enabled {
		return
	}
	if _, err := s.syncLocked(ctx, worker, config); err != nil {
		s.warnOnce(worker, err)
	}
}

// warnOnce logs a failure the first time it appears, and again when it
// changes, so an unreachable control server does not fill the log every
// interval. A success clears the memory.
func (s *Service) warnOnce(worker *entities.Worker, err error) {
	s.mu.Lock()
	previous := s.warned[worker.UUID]
	s.warned[worker.UUID] = err.Error()
	s.mu.Unlock()
	if previous != err.Error() {
		logger.Warn("gluetun sync failed, the qBittorrent listen port was left unchanged",
			"worker_id", worker.UUID.String(), "worker", worker.Name, "error", err.Error())
	}
}

func (s *Service) clearWarning(id uuid.UUID) {
	s.mu.Lock()
	delete(s.warned, id)
	s.mu.Unlock()
}

// SyncResult describes a completed sync.
type SyncResult struct {
	ForwardedPort int       `json:"forwarded_port"`
	PreviousPort  *int      `json:"previous_port"`
	Changed       bool      `json:"changed"`
	CheckedAt     time.Time `json:"checked_at"`
}

// Sync reads the forwarded port now and applies it to the worker, even when
// the automatic sync is disabled.
func (s *Service) Sync(ctx context.Context, worker *entities.Worker) (*SyncResult, error) {
	lock := s.lockFor(worker.UUID)
	lock.Lock()
	defer lock.Unlock()
	config, err := s.store.Get(ctx, worker.UUID)
	if errors.Is(err, gluetunrepo.ErrNotFound) {
		return nil, ErrNotConfigured
	}
	if err != nil {
		return nil, err
	}
	return s.syncLocked(ctx, worker, config)
}

func (s *Service) syncLocked(ctx context.Context, worker *entities.Worker, config *entities.GluetunConfig) (*SyncResult, error) {
	result, err := s.applyPort(ctx, worker, config)
	checkedAt := time.Now().UTC()
	state := entities.GluetunSyncState{CheckedAt: checkedAt}
	if err != nil {
		state.Error = err.Error()
	} else if result.Changed {
		state.SyncedAt = &checkedAt
		state.Port = &result.ForwardedPort
	}
	if recordErr := s.store.RecordSync(ctx, worker.UUID, state); recordErr != nil {
		logger.Warn("gluetun sync: saving the sync state failed", "worker_id", worker.UUID.String(), "error", recordErr.Error())
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrSyncFailed, err.Error())
	}
	result.CheckedAt = checkedAt
	s.clearWarning(worker.UUID)
	if result.Changed {
		s.recordEvent(ctx, worker, result)
	}
	return result, nil
}

// applyPort is the sync itself. Every failure returns before the qBittorrent
// port is written, except a write that could not be verified.
func (s *Service) applyPort(ctx context.Context, worker *entities.Worker, config *entities.GluetunConfig) (*SyncResult, error) {
	forwarded, err := s.client.ForwardedPort(ctx, config)
	if err != nil {
		return nil, err
	}
	state, err := s.workers.GetWorkerListenState(ctx, worker)
	if err != nil {
		return nil, fmt.Errorf("reading the qBittorrent listen port failed: %w", err)
	}
	result := &SyncResult{ForwardedPort: forwarded, PreviousPort: state.ListenPort}
	if state.ListenPort != nil && *state.ListenPort == forwarded {
		return result, nil
	}
	if err := s.workers.SetWorkerListenPort(ctx, worker, forwarded); err != nil {
		return nil, fmt.Errorf("setting the qBittorrent listen port failed: %w", err)
	}
	applied, err := s.workers.GetWorkerListenState(ctx, worker)
	if err != nil {
		return nil, fmt.Errorf("verifying the qBittorrent listen port failed: %w", err)
	}
	if applied.ListenPort == nil || *applied.ListenPort != forwarded {
		return nil, errors.New("qBittorrent did not keep the new listen port")
	}
	result.Changed = true
	return result, nil
}

func (s *Service) recordEvent(ctx context.Context, worker *entities.Worker, result *SyncResult) {
	oldValue := ""
	metadata := map[string]interface{}{"source": "gluetun", "port": result.ForwardedPort}
	if result.PreviousPort != nil {
		oldValue = fmt.Sprint(*result.PreviousPort)
		metadata["old_port"] = *result.PreviousPort
	}
	if err := s.events.Record(ctx, &entities.Event{
		WorkerID: worker.UUID,
		Type:     constants.EventTypeWorkerPortSynced,
		OldValue: oldValue,
		NewValue: fmt.Sprint(result.ForwardedPort),
		Metadata: metadata,
	}); err != nil {
		logger.Warn("gluetun sync: recording the event failed", "worker_id", worker.UUID.String(), "error", err.Error())
	}
}

// Config is a worker's Gluetun settings as the API shows them: credentials
// are only reported as set or not.
type Config struct {
	Configured    bool       `json:"configured"`
	Enabled       bool       `json:"enabled"`
	URL           string     `json:"url"`
	Username      string     `json:"username"`
	HasAPIKey     bool       `json:"has_api_key"`
	HasPassword   bool       `json:"has_password"`
	LastCheckedAt *time.Time `json:"last_checked_at"`
	LastSyncedAt  *time.Time `json:"last_synced_at"`
	LastPort      *int       `json:"last_port"`
	LastError     string     `json:"last_error"`
}

// ConfigInput updates a worker's settings. A nil field keeps its stored
// value; an empty credential clears it.
type ConfigInput struct {
	Enabled  *bool   `json:"enabled"`
	URL      *string `json:"url"`
	APIKey   *string `json:"api_key"`
	Username *string `json:"username"`
	Password *string `json:"password"`
}

func toConfig(config *entities.GluetunConfig) *Config {
	return &Config{
		Configured:    true,
		Enabled:       config.Enabled,
		URL:           config.URL,
		Username:      config.Username,
		HasAPIKey:     config.APIKey != "",
		HasPassword:   config.Password != "",
		LastCheckedAt: config.LastCheckedAt,
		LastSyncedAt:  config.LastSyncedAt,
		LastPort:      config.LastPort,
		LastError:     config.LastError,
	}
}

// GetConfig returns the worker's settings, or an unconfigured placeholder.
func (s *Service) GetConfig(ctx context.Context, workerID uuid.UUID) (*Config, error) {
	config, err := s.store.Get(ctx, workerID)
	if errors.Is(err, gluetunrepo.ErrNotFound) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	return toConfig(config), nil
}

// SaveConfig creates or updates the worker's settings. Everything is
// validated before anything is written.
func (s *Service) SaveConfig(ctx context.Context, workerID uuid.UUID, input ConfigInput) (*Config, error) {
	lock := s.lockFor(workerID)
	lock.Lock()
	defer lock.Unlock()

	current, err := s.store.Get(ctx, workerID)
	if err != nil && !errors.Is(err, gluetunrepo.ErrNotFound) {
		return nil, err
	}
	next := entities.GluetunConfig{WorkerUUID: workerID}
	if current != nil {
		next = *current
	}
	if input.Enabled != nil {
		next.Enabled = *input.Enabled
	}
	if input.URL != nil {
		next.URL = *input.URL
	}
	if input.APIKey != nil {
		next.APIKey = *input.APIKey
	}
	if input.Username != nil {
		next.Username = *input.Username
	}
	if input.Password != nil {
		next.Password = *input.Password
	}
	if next.URL, err = validateConfig(next); err != nil {
		return nil, fmt.Errorf("%w: %s", pkgerrors.ErrInvalidInput, err.Error())
	}
	if err := s.store.Save(ctx, next); err != nil {
		return nil, err
	}
	if !next.Enabled {
		s.clearWarning(workerID)
	}
	return s.GetConfig(ctx, workerID)
}

func validateConfig(config entities.GluetunConfig) (string, error) {
	if strings.TrimSpace(config.URL) == "" {
		return "", errors.New("url is required")
	}
	normalized, err := normalizeURL(config.URL)
	if err != nil {
		return "", err
	}
	for name, value := range map[string]string{"url": normalized, "api_key": config.APIKey, "username": config.Username, "password": config.Password} {
		if len(value) > maxFieldLength {
			return "", fmt.Errorf("%s must be at most %d characters", name, maxFieldLength)
		}
	}
	if config.APIKey != "" && (config.Username != "" || config.Password != "") {
		return "", errors.New("use either an api_key or a username and password, not both")
	}
	return normalized, nil
}

// DeleteConfig removes the worker's settings. The qBittorrent port stays as
// it is.
func (s *Service) DeleteConfig(ctx context.Context, workerID uuid.UUID) error {
	lock := s.lockFor(workerID)
	lock.Lock()
	defer lock.Unlock()
	s.clearWarning(workerID)
	return s.store.Delete(ctx, workerID)
}

// Status is a worker's connectivity picture. Each side is read live, and a
// side that cannot be read is reported in its own error field rather than
// failing the whole status.
type Status struct {
	GluetunConfigured bool       `json:"gluetun_configured"`
	GluetunEnabled    bool       `json:"gluetun_enabled"`
	VPNPublicIP       *string    `json:"vpn_public_ip"`
	ForwardedPort     *int       `json:"forwarded_port"`
	QBittorrentPort   *int       `json:"qbittorrent_port"`
	ConnectionStatus  string     `json:"connection_status"`
	InSync            *bool      `json:"in_sync"`
	LastCheckedAt     *time.Time `json:"last_checked_at"`
	LastSyncedAt      *time.Time `json:"last_synced_at"`
	LastError         string     `json:"last_error,omitempty"`
	GluetunError      string     `json:"gluetun_error,omitempty"`
	QBittorrentError  string     `json:"qbittorrent_error,omitempty"`
}

// Status reads the worker's qBittorrent connectivity and, when Gluetun is
// configured, the VPN address and forwarded port.
func (s *Service) Status(ctx context.Context, worker *entities.Worker) (*Status, error) {
	config, err := s.store.Get(ctx, worker.UUID)
	if err != nil && !errors.Is(err, gluetunrepo.ErrNotFound) {
		return nil, err
	}
	status := &Status{}
	var wg sync.WaitGroup
	if config != nil {
		status.GluetunConfigured = true
		status.GluetunEnabled = config.Enabled
		status.LastCheckedAt = config.LastCheckedAt
		status.LastSyncedAt = config.LastSyncedAt
		status.LastError = config.LastError
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.readGluetun(ctx, config, status)
		}()
	}
	if state, err := s.workers.GetWorkerListenState(ctx, worker); err != nil {
		status.QBittorrentError = err.Error()
	} else {
		status.QBittorrentPort = state.ListenPort
		status.ConnectionStatus = state.ConnectionStatus
	}
	wg.Wait()
	if status.ForwardedPort != nil && status.QBittorrentPort != nil {
		inSync := *status.ForwardedPort == *status.QBittorrentPort
		status.InSync = &inSync
	}
	return status, nil
}

func (s *Service) readGluetun(ctx context.Context, config *entities.GluetunConfig, status *Status) {
	var wg sync.WaitGroup
	var port int
	var ip string
	var portErr, ipErr error
	wg.Add(2)
	go func() { defer wg.Done(); port, portErr = s.client.ForwardedPort(ctx, config) }()
	go func() { defer wg.Done(); ip, ipErr = s.client.PublicIP(ctx, config) }()
	wg.Wait()
	if portErr == nil {
		status.ForwardedPort = &port
	}
	if ipErr == nil && ip != "" {
		status.VPNPublicIP = &ip
	}
	if err := errors.Join(portErr, ipErr); err != nil {
		status.GluetunError = strings.ReplaceAll(err.Error(), "\n", "; ")
	}
}
