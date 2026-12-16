// Package rsssource turns items a user marks in an external RSS reader into
// qBittorrent downloads. Items are always read from the reader itself, so a
// caller of the push trigger only names an item and can never inject a
// magnet; the reader is never modified, and deduplication lives in Gardarr.
package rsssource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	repo "github.com/jfxdev/gardarr/internal/repository/rsssource"
	"github.com/jfxdev/gardarr/internal/schemas"
	cryptoService "github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/internal/services/rsssource/greader"
	"github.com/jfxdev/gardarr/internal/services/rsssource/reader"
	"github.com/jfxdev/gardarr/pkg/logger"
)

const (
	minPollInterval  = 60
	maxPollInterval  = 7 * 24 * 60 * 60
	pollBatchSize    = 100
	tickInterval     = 30 * time.Second
	maxNameLength    = 100
	maxErrorLength   = 1000
	maxTriggerLength = 600
)

var (
	ErrInvalidInput   = errors.New("invalid RSS source")
	ErrSourceDisabled = errors.New("RSS source is disabled")
	ErrItemNotFound   = reader.ErrItemNotFound
)

// TaskCreator adds a magnet to a worker; workermanager.Service implements it.
type TaskCreator interface {
	CreateWorkerTask(ctx context.Context, id string, schema schemas.TaskCreateSchema) (*entities.Task, error)
}

// ReaderFactory builds the reader client for a source kind.
type ReaderFactory func(kind string, cfg reader.Config) (reader.Reader, error)

// DefaultReaderFactory knows every built-in reader protocol.
func DefaultReaderFactory(kind string, cfg reader.Config) (reader.Reader, error) {
	switch kind {
	case entities.RSSSourceKindGReader:
		return greader.New(cfg, &http.Client{Timeout: 20 * time.Second})
	default:
		return nil, fmt.Errorf("%w: unknown kind %q", ErrInvalidInput, kind)
	}
}

// Kinds lists the supported reader kinds.
func Kinds() []string { return []string{entities.RSSSourceKindGReader} }

type Input struct {
	Name                string
	Kind                string
	BaseURL             string
	Username            string
	Secret              string
	Trigger             string
	PollIntervalSeconds int
	Enabled             bool
}

type PatchInput struct {
	Name                *string
	BaseURL             *string
	Username            *string
	Secret              *string
	Trigger             *string
	PollIntervalSeconds *int
	Enabled             *bool
}

type RuleInput struct {
	FeedID     string
	FeedTitle  string
	WorkerUUID uuid.UUID
	Category   string
	Tags       []string
	Enabled    bool
}

type RulePatchInput struct {
	FeedTitle  *string
	WorkerUUID *uuid.UUID
	Category   *string
	Tags       *[]string
	Enabled    *bool
}

// GrabResult is the outcome of one grab. Status is "duplicate" when the item
// had already been processed; Grab then holds the earlier record.
type GrabResult struct {
	Status string                  `json:"status"`
	Grab   *entities.RSSSourceGrab `json:"grab"`
}

type cachedReader struct {
	reader    reader.Reader
	updatedAt time.Time
}

type Service struct {
	repo      *repo.Repository
	crypto    *cryptoService.CryptoService
	tasks     TaskCreator
	newReader ReaderFactory

	mu      sync.Mutex
	readers map[uuid.UUID]cachedReader
	polling sync.Mutex
}

func NewService(db *database.Database, crypto *cryptoService.CryptoService, tasks TaskCreator, factory ReaderFactory) *Service {
	if factory == nil {
		factory = DefaultReaderFactory
	}
	return &Service{repo: repo.NewRepository(db), crypto: crypto, tasks: tasks, newReader: factory, readers: make(map[uuid.UUID]cachedReader)}
}

// Start polls due sources in the background until ctx ends.
func (s *Service) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(tickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.PollDue(ctx, time.Now())
			}
		}
	}()
}

// PollDue polls every enabled source whose interval has elapsed at now. A
// poll still running makes a new call return at once.
func (s *Service) PollDue(ctx context.Context, now time.Time) {
	if !s.polling.TryLock() {
		return
	}
	defer s.polling.Unlock()
	sources, err := s.repo.List(ctx, true)
	if err != nil {
		logger.Debug("rss sources: list failed", "error", err.Error())
		return
	}
	for _, source := range sources {
		if !isDue(source, now) {
			continue
		}
		pollErr := ""
		if err := s.pollSource(ctx, source); err != nil {
			pollErr = truncate(err.Error(), maxErrorLength)
			logger.Debug("rss sources: poll failed", "source_id", source.UUID.String(), "error", pollErr)
		}
		if err := s.repo.SetPollResult(ctx, source.UUID, now, pollErr); err != nil {
			logger.Debug("rss sources: store poll result failed", "source_id", source.UUID.String(), "error", err.Error())
		}
	}
}

func isDue(source *entities.RSSSource, now time.Time) bool {
	if source.PollIntervalSeconds <= 0 {
		return false
	}
	if source.LastPolledAt == nil {
		return true
	}
	return now.Sub(*source.LastPolledAt) >= time.Duration(source.PollIntervalSeconds)*time.Second
}

func (s *Service) pollSource(ctx context.Context, source *entities.RSSSource) error {
	client, err := s.readerFor(source)
	if err != nil {
		return err
	}
	items, err := client.ListTriggered(ctx, source.Trigger, pollBatchSize)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	known, err := s.repo.KnownItemIDs(ctx, source.UUID, ids)
	if err != nil {
		return err
	}
	for i := range items {
		if known[items[i].ID] {
			continue
		}
		if _, err := s.grabItem(ctx, source, &items[i], entities.RSSGrabTriggerPoll, false); err != nil {
			return err
		}
	}
	return nil
}

// Grab processes one item named by the caller (the push trigger). An item
// whose earlier attempt failed or had no rule or magnet is tried again.
func (s *Service) Grab(ctx context.Context, sourceID uuid.UUID, itemID string) (*GrabResult, error) {
	source, err := s.repo.Get(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if !source.Enabled {
		return nil, ErrSourceDisabled
	}
	client, err := s.readerFor(source)
	if err != nil {
		return nil, err
	}
	item, err := client.GetItem(ctx, itemID)
	if err != nil {
		return nil, err
	}
	return s.grabItem(ctx, source, item, entities.RSSGrabTriggerPush, true)
}

func (s *Service) grabItem(ctx context.Context, source *entities.RSSSource, item *reader.Item, trigger string, retry bool) (*GrabResult, error) {
	claimed, err := s.repo.ClaimGrab(ctx, source.UUID, item.ID, trigger, retry)
	if err != nil {
		return nil, err
	}
	if !claimed {
		existing, err := s.repo.GetGrab(ctx, source.UUID, item.ID)
		if err != nil {
			return nil, err
		}
		return &GrabResult{Status: entities.RSSGrabStatusDuplicate, Grab: existing}, nil
	}

	grab := s.process(ctx, source, item)
	stored, err := s.repo.FinishGrab(ctx, grab)
	if err != nil {
		return nil, err
	}
	return &GrabResult{Status: stored.Status, Grab: stored}, nil
}

func (s *Service) process(ctx context.Context, source *entities.RSSSource, item *reader.Item) entities.RSSSourceGrab {
	grab := entities.RSSSourceGrab{SourceUUID: source.UUID, ItemID: item.ID, FeedID: item.FeedID, Title: item.Title}
	rule, err := s.repo.FindEnabledRule(ctx, source.UUID, item.FeedID)
	if errors.Is(err, repo.ErrRuleNotFound) {
		grab.Status = entities.RSSGrabStatusNoRule
		return grab
	}
	if err != nil {
		grab.Status, grab.Error = entities.RSSGrabStatusFailed, truncate(err.Error(), maxErrorLength)
		return grab
	}
	workerID := rule.WorkerUUID
	grab.WorkerUUID = &workerID

	grab.MagnetURI = ExtractMagnet(item.Content)
	if grab.MagnetURI == "" {
		grab.Status = entities.RSSGrabStatusNoMagnet
		return grab
	}
	_, err = s.tasks.CreateWorkerTask(ctx, rule.WorkerUUID.String(), schemas.TaskCreateSchema{MagnetURI: grab.MagnetURI, Category: rule.Category, Tags: rule.Tags})
	if err != nil {
		grab.Status, grab.Error = entities.RSSGrabStatusFailed, truncate(err.Error(), maxErrorLength)
		return grab
	}
	grab.Status = entities.RSSGrabStatusSent
	return grab
}

func (s *Service) readerFor(source *entities.RSSSource) (reader.Reader, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cached, ok := s.readers[source.UUID]; ok && cached.updatedAt.Equal(source.UpdatedAt) {
		return cached.reader, nil
	}
	secret := ""
	if source.EncryptedSecret != "" {
		value, err := s.crypto.Decrypt(source.EncryptedSecret)
		if err != nil {
			return nil, fmt.Errorf("decrypt RSS source secret: %w", err)
		}
		secret = value
	}
	client, err := s.newReader(source.Kind, reader.Config{BaseURL: source.BaseURL, Username: source.Username, Secret: secret})
	if err != nil {
		return nil, err
	}
	s.readers[source.UUID] = cachedReader{reader: client, updatedAt: source.UpdatedAt}
	return client, nil
}

func (s *Service) forget(id uuid.UUID) {
	s.mu.Lock()
	delete(s.readers, id)
	s.mu.Unlock()
}

func (s *Service) Create(ctx context.Context, input Input) (*entities.RSSSource, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Kind = strings.TrimSpace(input.Kind)
	if input.Kind == "" {
		input.Kind = entities.RSSSourceKindGReader
	}
	input.Trigger = strings.TrimSpace(input.Trigger)
	if input.Trigger == "" && input.Kind == entities.RSSSourceKindGReader {
		input.Trigger = greader.DefaultTrigger
	}
	if err := validate(input.Name, input.Trigger, input.PollIntervalSeconds); err != nil {
		return nil, err
	}
	if _, err := s.newReader(input.Kind, reader.Config{BaseURL: input.BaseURL, Username: input.Username, Secret: input.Secret}); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
	}
	encrypted := ""
	if input.Secret != "" {
		value, err := s.crypto.Encrypt(input.Secret)
		if err != nil {
			return nil, err
		}
		encrypted = value
	}
	return s.repo.Create(ctx, entities.RSSSource{
		Name: input.Name, Kind: input.Kind, BaseURL: strings.TrimRight(strings.TrimSpace(input.BaseURL), "/"),
		Username: strings.TrimSpace(input.Username), EncryptedSecret: encrypted, Trigger: input.Trigger,
		PollIntervalSeconds: input.PollIntervalSeconds, Enabled: input.Enabled,
	})
}

func (s *Service) List(ctx context.Context) ([]*entities.RSSSource, error) {
	return s.repo.List(ctx, false)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (*entities.RSSSource, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) Patch(ctx context.Context, id uuid.UUID, input PatchInput) (*entities.RSSSource, error) {
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	updates := map[string]interface{}{}
	name, trigger, interval := current.Name, current.Trigger, current.PollIntervalSeconds
	if input.Name != nil {
		name = strings.TrimSpace(*input.Name)
		updates["name"] = name
	}
	if input.Trigger != nil {
		trigger = strings.TrimSpace(*input.Trigger)
		updates["trigger"] = trigger
	}
	if input.PollIntervalSeconds != nil {
		interval = *input.PollIntervalSeconds
		updates["poll_interval_seconds"] = interval
	}
	if err := validate(name, trigger, interval); err != nil {
		return nil, err
	}
	baseURL, username := current.BaseURL, current.Username
	if input.BaseURL != nil {
		baseURL = strings.TrimRight(strings.TrimSpace(*input.BaseURL), "/")
		updates["base_url"] = baseURL
	}
	if input.Username != nil {
		username = strings.TrimSpace(*input.Username)
		updates["username"] = username
	}
	if input.BaseURL != nil || input.Username != nil {
		if _, err := s.newReader(current.Kind, reader.Config{BaseURL: baseURL, Username: username}); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
		}
	}
	if input.Secret != nil && *input.Secret != "" {
		encrypted, err := s.crypto.Encrypt(*input.Secret)
		if err != nil {
			return nil, err
		}
		updates["encrypted_secret"] = encrypted
	}
	if input.Enabled != nil {
		updates["enabled"] = *input.Enabled
	}
	s.forget(id)
	return s.repo.Patch(ctx, id, updates)
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	s.forget(id)
	return s.repo.Delete(ctx, id)
}

// Test checks the stored address and credentials of a source.
func (s *Service) Test(ctx context.Context, id uuid.UUID) error {
	source, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	client, err := s.readerFor(source)
	if err != nil {
		return err
	}
	return client.Test(ctx)
}

// ListFeeds lists the reader's subscriptions, to pick feeds for rules.
func (s *Service) ListFeeds(ctx context.Context, id uuid.UUID) ([]reader.Feed, error) {
	source, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	client, err := s.readerFor(source)
	if err != nil {
		return nil, err
	}
	return client.ListFeeds(ctx)
}

func (s *Service) CreateRule(ctx context.Context, sourceID uuid.UUID, input RuleInput) (*entities.RSSSourceRule, error) {
	if _, err := s.repo.Get(ctx, sourceID); err != nil {
		return nil, err
	}
	input.FeedID = strings.TrimSpace(input.FeedID)
	if input.FeedID == "" || input.WorkerUUID == uuid.Nil {
		return nil, fmt.Errorf("%w: feed_id and worker_id are required", ErrInvalidInput)
	}
	return s.repo.CreateRule(ctx, entities.RSSSourceRule{
		SourceUUID: sourceID, FeedID: input.FeedID, FeedTitle: strings.TrimSpace(input.FeedTitle),
		WorkerUUID: input.WorkerUUID, Category: strings.TrimSpace(input.Category), Tags: cleanTags(input.Tags), Enabled: input.Enabled,
	})
}

func (s *Service) ListRules(ctx context.Context, sourceID uuid.UUID) ([]*entities.RSSSourceRule, error) {
	if _, err := s.repo.Get(ctx, sourceID); err != nil {
		return nil, err
	}
	return s.repo.ListRules(ctx, sourceID)
}

func (s *Service) PatchRule(ctx context.Context, sourceID, ruleID uuid.UUID, input RulePatchInput) (*entities.RSSSourceRule, error) {
	updates := map[string]interface{}{}
	if input.FeedTitle != nil {
		updates["feed_title"] = strings.TrimSpace(*input.FeedTitle)
	}
	if input.WorkerUUID != nil {
		if *input.WorkerUUID == uuid.Nil {
			return nil, fmt.Errorf("%w: worker_id is required", ErrInvalidInput)
		}
		updates["worker_uuid"] = *input.WorkerUUID
	}
	if input.Category != nil {
		updates["category"] = strings.TrimSpace(*input.Category)
	}
	if input.Tags != nil {
		updates["tags"] = cleanTags(*input.Tags)
	}
	if input.Enabled != nil {
		updates["enabled"] = *input.Enabled
	}
	return s.repo.PatchRule(ctx, sourceID, ruleID, updates)
}

func (s *Service) DeleteRule(ctx context.Context, sourceID, ruleID uuid.UUID) error {
	return s.repo.DeleteRule(ctx, sourceID, ruleID)
}

func (s *Service) ListGrabs(ctx context.Context, sourceID uuid.UUID, limit, offset int) ([]*entities.RSSSourceGrab, int64, error) {
	if _, err := s.repo.Get(ctx, sourceID); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return s.repo.ListGrabs(ctx, sourceID, limit, offset)
}

func validate(name, trigger string, interval int) error {
	if name == "" || len(name) > maxNameLength {
		return fmt.Errorf("%w: name must have 1 to %d characters", ErrInvalidInput, maxNameLength)
	}
	if len(trigger) > maxTriggerLength {
		return fmt.Errorf("%w: trigger is too long", ErrInvalidInput)
	}
	if interval != 0 && (interval < minPollInterval || interval > maxPollInterval) {
		return fmt.Errorf("%w: poll interval must be 0 (push only) or between %d and %d seconds", ErrInvalidInput, minPollInterval, maxPollInterval)
	}
	return nil
}

func cleanTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := map[string]bool{}
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
	}
	return out
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
