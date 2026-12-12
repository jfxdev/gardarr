package push

import (
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	repository "github.com/jfxdev/gardarr/internal/repository/push"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/pkg/filters"
	"gorm.io/gorm"
)

var ErrInvalidInput = errors.New("invalid push subscription or preferences")

const (
	deliveryTimeout = 8 * time.Second
	deliveryLimit   = 3
	deliveryPeriod  = time.Minute
)

type Service struct {
	repository *repository.Repository
	crypto     *crypto.CryptoService
	publicKey  string
	privateKey string
	subject    string
	send       func(context.Context, []byte, *webpush.Subscription, *webpush.Options) (*http.Response, error)
	client     *http.Client
	mu         sync.Mutex
	attempts   map[uuid.UUID][]time.Time
}

type Registration struct {
	Subscription webpush.Subscription `json:"subscription"`
	Locale       string               `json:"locale"`
	Label        string               `json:"label"`
}

type Preferences struct {
	Label     *string   `json:"label"`
	ShowNames *bool     `json:"show_names"`
	Events    *[]string `json:"events"`
}

type Device struct {
	ID         uuid.UUID `json:"id"`
	Current    bool      `json:"current"`
	Label      string    `json:"label"`
	ShowNames  bool      `json:"show_names"`
	Events     []string  `json:"events"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

type Config struct {
	PublicKey string   `json:"public_key"`
	Devices   []Device `json:"devices"`
}

func NewService(ctx context.Context, db *database.Database, cryptoSvc *crypto.CryptoService, publicURL string) (*Service, error) {
	repo := repository.NewRepository(db)
	keys, err := repo.Keys(ctx)
	if err != nil {
		return nil, err
	}
	if keys.VAPIDPublicKey == "" && keys.VAPIDPrivateKey == "" {
		privateKey, publicKey, err := webpush.GenerateVAPIDKeys()
		if err != nil {
			return nil, err
		}
		encrypted, err := cryptoSvc.Encrypt(privateKey)
		if err != nil {
			return nil, err
		}
		if err := repo.InitializeKeys(ctx, publicKey, encrypted); err != nil {
			return nil, err
		}
		keys, err = repo.Keys(ctx)
		if err != nil {
			return nil, err
		}
	}
	privateKey, err := cryptoSvc.Decrypt(keys.VAPIDPrivateKey)
	if err != nil || keys.VAPIDPublicKey == "" {
		return nil, errors.New("could not load stored VAPID key pair")
	}

	subject := "https://github.com/jfxdev/gardarr"
	if strings.HasPrefix(publicURL, "https://") && !strings.HasPrefix(publicURL, "https://localhost") {
		subject = publicURL
	}
	return &Service{
		repository: repo, crypto: cryptoSvc, publicKey: keys.VAPIDPublicKey, privateKey: privateKey,
		subject: subject, send: webpush.SendNotificationWithContext, client: newHTTPClient(),
		attempts: make(map[uuid.UUID][]time.Time),
	}, nil
}

func (s *Service) Config(ctx context.Context, user, current uuid.UUID) (Config, error) {
	rows, filters, err := s.repository.Devices(ctx, user)
	if err != nil {
		return Config{}, err
	}
	events := make(map[uuid.UUID][]string, len(rows))
	for _, filter := range filters {
		events[filter.IntegrationID] = append(events[filter.IntegrationID], filterKind(filter))
	}

	devices := make([]Device, 0, len(rows))
	for _, row := range rows {
		kinds := events[row.UUID]
		if kinds == nil {
			kinds = []string{}
		}
		devices = append(devices, Device{ID: row.UUID, Current: row.BrowserID == current,
			Label: row.Label, ShowNames: row.ShowNames, Events: kinds, LastSeenAt: row.LastSeenAt})
	}
	return Config{PublicKey: s.publicKey, Devices: devices}, nil
}

func (s *Service) Register(ctx context.Context, user, browser, session uuid.UUID, input Registration) (uuid.UUID, error) {
	label := strings.TrimSpace(input.Label)
	if !validLabel(label) || (input.Locale != "en-US" && input.Locale != "pt-BR") ||
		!validSubscription(input.Subscription) {
		return uuid.Nil, ErrInvalidInput
	}
	if browser == uuid.Nil {
		browser = uuid.New()
	}
	encoded, err := json.Marshal(input.Subscription)
	if err != nil {
		return uuid.Nil, err
	}
	encrypted, err := s.crypto.Encrypt(string(encoded))
	if err != nil {
		return uuid.Nil, err
	}
	digest := sha256.Sum256([]byte(input.Subscription.Endpoint))
	device := models.PushSubscription{UUID: uuid.New(), BrowserID: browser, UserUUID: user, EndpointHash: hex.EncodeToString(digest[:]),
		Credentials: encrypted, Label: label, Locale: input.Locale}
	defaults := []models.EventFilter{eventFilter("completed"), eventFilter("error")}
	if err := s.repository.Register(ctx, &device, session, defaults); err != nil {
		return uuid.Nil, err
	}
	return device.BrowserID, nil
}

func validLabel(label string) bool {
	return label != "" && utf8.RuneCountInString(label) <= 80
}

func validSubscription(subscription webpush.Subscription) bool {
	if !validEndpoint(subscription.Endpoint) {
		return false
	}
	key, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(subscription.Keys.P256dh, "="))
	if err != nil {
		return false
	}
	if _, err := ecdh.P256().NewPublicKey(key); err != nil {
		return false
	}
	auth, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(subscription.Keys.Auth, "="))
	return err == nil && len(auth) == 16
}

func (s *Service) Update(ctx context.Context, user, id uuid.UUID, input Preferences) error {
	updates := make(map[string]any, 2)
	if input.Label != nil {
		label := strings.TrimSpace(*input.Label)
		if !validLabel(label) {
			return ErrInvalidInput
		}
		updates["label"] = label
	}
	if input.ShowNames != nil {
		updates["show_names"] = *input.ShowNames
	}
	var filters []models.EventFilter
	if input.Events != nil {
		filters = make([]models.EventFilter, 0, len(*input.Events))
		seen := make(map[string]bool)
		for _, kind := range *input.Events {
			filter := eventFilter(kind)
			if filter.EventTypeFilter == "" || seen[kind] {
				return ErrInvalidInput
			}
			seen[kind] = true
			filters = append(filters, filter)
		}
	}
	return s.repository.Update(ctx, user, id, updates, filters)
}

func (s *Service) Delete(ctx context.Context, user, id uuid.UUID) error {
	return s.repository.Delete(ctx, user, id)
}

func eventFilter(kind string) models.EventFilter {
	switch kind {
	case "completed":
		return models.EventFilter{EventTypeFilter: constants.EventTypeTorrentCompleted}
	case "error":
		statuses, _ := json.Marshal([]string{constants.TaskStatusError, constants.TaskStatusMissingFiles})
		return models.EventFilter{EventTypeFilter: constants.EventTypeTorrentStateChange, StatusFilter: string(statuses)}
	case "added":
		return models.EventFilter{EventTypeFilter: constants.EventTypeTorrentAdded}
	case "removed":
		return models.EventFilter{EventTypeFilter: constants.EventTypeTorrentRemoved}
	case "state":
		return models.EventFilter{EventTypeFilter: constants.EventTypeTorrentStateChange}
	default:
		return models.EventFilter{}
	}
}

func filterKind(filter models.EventFilter) string {
	switch filter.EventTypeFilter {
	case constants.EventTypeTorrentCompleted:
		return "completed"
	case constants.EventTypeTorrentAdded:
		return "added"
	case constants.EventTypeTorrentRemoved:
		return "removed"
	default:
		if filter.StatusFilter != "" {
			return "error"
		}
		return "state"
	}
}

func match(filter models.EventFilter, event *entities.Event) bool {
	kind := filterKind(filter)
	errorState := event.NewValue == constants.TaskStatusError || event.NewValue == constants.TaskStatusMissingFiles
	if kind == "state" && errorState {
		return false
	}
	if kind == "error" && event.NewValue == event.OldValue {
		return false
	}
	criteria := entities.EventFilter{EventTypeFilter: filter.EventTypeFilter}
	if filter.StatusFilter != "" {
		if err := json.Unmarshal([]byte(filter.StatusFilter), &criteria.StatusFilter); err != nil {
			return false
		}
	}
	return filters.MatchesEvent(&criteria, event)
}

// Start runs a fixed number of consumers on a dedicated event subscription.
func (s *Service) Start(ctx context.Context, events <-chan *entities.Event) {
	for range 4 {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case event, ok := <-events:
					if !ok {
						return
					}
					if event != nil {
						s.deliver(ctx, event)
					}
				}
			}
		}()
	}
	go func() {
		ticker := time.NewTicker(deliveryPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				s.client.CloseIdleConnections()
				return
			case now := <-ticker.C:
				s.pruneAttempts(now)
			}
		}
	}()
}

func (s *Service) deliver(ctx context.Context, event *entities.Event) {
	if event.TaskHash == "" || event.WorkerID == uuid.Nil {
		return
	}
	list, err := s.repository.FiltersForEvent(ctx, event.Type)
	if err != nil {
		slog.Warn("could not load push event filters")
		return
	}
	matched := make(map[uuid.UUID]bool)
	for _, filter := range list {
		id := filter.IntegrationID
		if ctx.Err() != nil {
			return
		}
		if matched[id] || !match(filter, event) {
			continue
		}
		matched[id] = true
		device, err := s.repository.Device(ctx, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			slog.Warn("could not load push device", "device_id", id)
			continue
		}
		if s.allow(id, time.Now()) {
			s.deliverToDevice(ctx, device, filterKind(filter), event)
		}
	}
}

type notification struct {
	EventID uuid.UUID `json:"event_id"`
	Kind    string    `json:"kind"`
	Locale  string    `json:"locale"`
	Name    string    `json:"name,omitempty"`
}

func (s *Service) deliverToDevice(ctx context.Context, device models.PushSubscription, kind string, event *entities.Event) {
	encoded, err := s.crypto.Decrypt(device.Credentials)
	if err != nil {
		slog.Warn("could not decrypt push device", "device_id", device.UUID)
		return
	}
	var subscription webpush.Subscription
	if err := json.Unmarshal([]byte(encoded), &subscription); err != nil || !validEndpoint(subscription.Endpoint) {
		slog.Warn("invalid stored push device", "device_id", device.UUID)
		return
	}
	payload := notification{EventID: event.UUID, Kind: kind, Locale: device.Locale}
	if device.ShowNames {
		name, _ := event.Metadata["name"].(string)
		runes := []rune(name)
		payload.Name = string(runes[:min(len(runes), 120)])
	}
	data, err := json.Marshal(payload)
	if err != nil {
		slog.Warn("could not encode push notification", "device_id", device.UUID)
		return
	}
	sendCtx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()
	response, err := s.send(sendCtx, data, &subscription, &webpush.Options{
		Subscriber: s.subject, VAPIDPublicKey: s.publicKey, VAPIDPrivateKey: s.privateKey,
		TTL: 300, HTTPClient: s.client,
	})
	if err != nil {
		slog.Warn("push delivery failed", "device_id", device.UUID)
		return
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone:
		if err := s.repository.DeleteExpired(ctx, device); err != nil {
			slog.Warn("could not delete expired push device", "device_id", device.UUID)
		}
	case response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices:
		slog.Warn("push provider rejected notification", "device_id", device.UUID, "status", response.StatusCode)
	}
}

func (s *Service) allow(id uuid.UUID, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	times := recentAttempts(s.attempts[id], now)
	if len(times) >= deliveryLimit {
		return false
	}
	s.attempts[id] = append(times, now)
	return true
}

func (s *Service) pruneAttempts(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, times := range s.attempts {
		if len(recentAttempts(times, now)) == 0 {
			delete(s.attempts, id)
		}
	}
}

func recentAttempts(times []time.Time, now time.Time) []time.Time {
	for len(times) > 0 && now.Sub(times[0]) >= deliveryPeriod {
		times = times[1:]
	}
	return times
}
