package push

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	events "github.com/jfxdev/gardarr/internal/services/events"
	"github.com/jfxdev/gardarr/internal/services/session"
	"github.com/jfxdev/gardarr/internal/services/settings"
	"github.com/stretchr/testify/require"
)

func setup(t *testing.T) (*Service, *database.Database, *crypto.CryptoService, *entities.Session) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	db := database.SetupTestDBWithForeignKeys(t)
	keys, err := crypto.NewCryptoService()
	require.NoError(t, err)
	require.NoError(t, settings.NewService(db).Initialize(t.Context()))
	service, err := NewService(t.Context(), db, keys, "https://gardarr.example.test")
	require.NoError(t, err)
	user := models.User{Email: "push@example.test", Username: "push", Role: "user"}
	require.NoError(t, db.DB.Create(&user).Error)
	session, err := session.NewService(db).CreateSession(t.Context(), user.UUID, user.Role, "test", "127.0.0.1")
	require.NoError(t, err)
	return service, db, keys, session
}

func subscription(t *testing.T, endpoint string) Registration {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	return Registration{
		Label: "Laptop", Locale: "pt-BR",
		Subscription: webpush.Subscription{Endpoint: endpoint, Keys: webpush.Keys{
			P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
			Auth:   base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		}},
	}
}

func TestVAPIDPersistsAndDeviceCredentialsAreEncrypted(t *testing.T) {
	svc, db, cryptoSvc, session := setup(t)
	input := subscription(t, "https://fcm.googleapis.com/fcm/send/browser-one")
	id, err := svc.Register(t.Context(), session.UserUUID, uuid.Nil, session.ID, input)
	require.NoError(t, err)

	config, err := svc.Config(t.Context(), session.UserUUID, id)
	require.NoError(t, err)
	require.Len(t, config.Devices, 1)
	require.NotEqual(t, id, config.Devices[0].ID)
	device, err := svc.repository.Device(t.Context(), config.Devices[0].ID)
	require.NoError(t, err)
	require.NotContains(t, device.Credentials, input.Subscription.Endpoint)
	require.NotContains(t, device.Credentials, input.Subscription.Keys.P256dh)
	require.Equal(t, time.UTC, device.LastSeenAt.Location())

	keys, err := svc.repository.Keys(t.Context())
	require.NoError(t, err)
	require.NotEqual(t, svc.privateKey, keys.VAPIDPrivateKey)
	require.Equal(t, svc.publicKey, keys.VAPIDPublicKey)
	restarted, err := NewService(t.Context(), db, cryptoSvc, "http://localhost")
	require.NoError(t, err)
	require.Equal(t, svc.publicKey, restarted.publicKey)
	require.Equal(t, svc.privateKey, restarted.privateKey)

	updated := "Renamed"
	require.NoError(t, svc.Update(t.Context(), session.UserUUID, device.UUID, Preferences{Label: &updated}))
	again, err := restarted.Register(t.Context(), session.UserUUID, uuid.Nil, session.ID, input)
	require.NoError(t, err)
	require.Equal(t, id, again)
	again, err = restarted.Register(t.Context(), session.UserUUID, id, session.ID, input)
	require.NoError(t, err)
	require.Equal(t, id, again)

	cfg, err := svc.Config(t.Context(), session.UserUUID, id)
	require.NoError(t, err)
	require.Len(t, cfg.Devices, 1)
	require.True(t, cfg.Devices[0].Current)
	require.Equal(t, updated, cfg.Devices[0].Label)
	require.ElementsMatch(t, []string{"completed", "error"}, cfg.Devices[0].Events)
	require.False(t, cfg.Devices[0].ShowNames)
}

func TestDeliveryFiltersPrivacyExpiryAndRateLimit(t *testing.T) {
	svc, _, _, session := setup(t)
	id, err := svc.Register(t.Context(), session.UserUUID, uuid.Nil, session.ID,
		subscription(t, "https://updates.push.services.mozilla.com/wpush/v2/browser-one"))
	require.NoError(t, err)
	second, err := svc.Register(t.Context(), session.UserUUID, uuid.Nil, session.ID,
		subscription(t, "https://web.push.apple.com/browser-two"))
	require.NoError(t, err)

	showNames := true
	chosen := []string{"error", "state", "added", "removed"}
	cfg, err := svc.Config(t.Context(), session.UserUUID, second)
	require.NoError(t, err)
	var secondID uuid.UUID
	for _, device := range cfg.Devices {
		if device.Current {
			secondID = device.ID
		}
	}
	require.NotEqual(t, uuid.Nil, secondID)
	require.NoError(t, svc.Update(t.Context(), session.UserUUID, secondID, Preferences{ShowNames: &showNames, Events: &chosen}))
	invalid := []string{"completed", "unrecognized"}
	require.ErrorIs(t, svc.Update(t.Context(), session.UserUUID, secondID, Preferences{Events: &invalid}), ErrInvalidInput)
	invalid = []string{"completed", "completed"}
	require.ErrorIs(t, svc.Update(t.Context(), session.UserUUID, secondID, Preferences{Events: &invalid}), ErrInvalidInput)

	var messages []notification
	status := http.StatusCreated
	svc.send = func(ctx context.Context, data []byte, _ *webpush.Subscription, options *webpush.Options) (*http.Response, error) {
		_, bounded := ctx.Deadline()
		require.True(t, bounded)
		require.Equal(t, 300, options.TTL)
		require.Equal(t, svc.publicKey, options.VAPIDPublicKey)
		var message notification
		require.NoError(t, json.Unmarshal(data, &message))
		messages = append(messages, message)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	event := &entities.Event{
		UUID: uuid.New(), WorkerID: uuid.New(), TaskHash: "hash",
		Type: constants.EventTypeTorrentCompleted, Metadata: map[string]any{"name": "Private torrent"},
	}
	for range 4 {
		svc.deliver(t.Context(), event)
	}
	require.Len(t, messages, 3)
	require.Equal(t, notification{EventID: event.UUID, Kind: "completed", Locale: "pt-BR"}, messages[0])

	event.Type, event.NewValue = constants.EventTypeTorrentStateChange, constants.TaskStatusMissingFiles
	status = http.StatusGone
	svc.deliver(t.Context(), event)
	require.Len(t, messages, 4)
	require.Equal(t, notification{EventID: event.UUID, Kind: "error", Locale: "pt-BR", Name: "Private torrent"}, messages[3])
	cfg, err = svc.Config(t.Context(), session.UserUUID, id)
	require.NoError(t, err)
	require.Len(t, cfg.Devices, 1)
	require.True(t, cfg.Devices[0].Current)

	svc.pruneAttempts(time.Now().Add(time.Minute))
	status = http.StatusTooManyRequests
	svc.deliver(t.Context(), event)
	require.Len(t, messages, 5)
	status = http.StatusNotFound
	svc.deliver(t.Context(), event)
	cfg, err = svc.Config(t.Context(), session.UserUUID, id)
	require.NoError(t, err)
	require.Empty(t, cfg.Devices)
}

func TestFailedDeliveryDoesNotRevoke(t *testing.T) {
	svc, _, _, session := setup(t)
	_, err := svc.Register(t.Context(), session.UserUUID, uuid.Nil, session.ID, subscription(t, "https://fcm.googleapis.com/fcm/send/laptop"))
	require.NoError(t, err)
	svc.send = func(context.Context, []byte, *webpush.Subscription, *webpush.Options) (*http.Response, error) {
		return nil, errors.New("provider unreachable")
	}
	svc.deliver(t.Context(), &entities.Event{
		UUID: uuid.New(), WorkerID: uuid.New(), TaskHash: "hash", Type: constants.EventTypeTorrentCompleted,
	})
	cfg, err := svc.Config(t.Context(), session.UserUUID, uuid.Nil)
	require.NoError(t, err)
	require.Len(t, cfg.Devices, 1)
}

func TestSubscriptionValidation(t *testing.T) {
	valid := subscription(t, "https://fcm.googleapis.com/fcm/send/test")
	require.True(t, validSubscription(valid.Subscription))
	for _, endpoint := range []string{
		"http://fcm.googleapis.com/fcm/send/test",
		"https://fcm.googleapis.com:442/fcm/send/test",
		"https://fcm.googleapis.com/unrelated",
		"https://fcm.googleapis.com/fcm/send/test?token=value",
		"https://localhost/fcm/send/test",
		"https://web.push.apple.com.example.test/example",
		"https://user@web.push.apple.com/example",
	} {
		changed := valid.Subscription
		changed.Endpoint = endpoint
		require.False(t, validSubscription(changed), endpoint)
	}
	invalidKey := valid.Subscription
	invalidKey.Keys.P256dh = "bad!"
	require.False(t, validSubscription(invalidKey))
	invalidKey.Keys.P256dh = valid.Subscription.Keys.P256dh
	invalidKey.Keys.Auth = "short"
	require.False(t, validSubscription(invalidKey))
	for _, address := range []string{"::1", "127.0.0.1", "192.168.0.1", "100.64.0.1", "::ffff:192.168.0.1", "169.254.1.1", "fd00::1"} {
		require.False(t, publicIP(netip.MustParseAddr(address)), address)
	}
	require.True(t, publicIP(netip.MustParseAddr("8.8.8.8")))
	require.True(t, publicIP(netip.MustParseAddr("2606:4700:4700::1111")))
	require.ErrorIs(t, newHTTPClient().CheckRedirect(nil, nil), http.ErrUseLastResponse)
}

func TestEventStreamReachesPushSender(t *testing.T) {
	svc, db, _, session := setup(t)
	_, err := svc.Register(t.Context(), session.UserUUID, uuid.Nil, session.ID,
		subscription(t, "https://fcm.googleapis.com/fcm/send/smoke"))
	require.NoError(t, err)
	eventService, err := events.NewService(db)
	require.NoError(t, err)

	got := make(chan notification, 1)
	svc.send = func(_ context.Context, data []byte, _ *webpush.Subscription, _ *webpush.Options) (*http.Response, error) {
		var message notification
		if err := json.Unmarshal(data, &message); err != nil {
			return nil, err
		}
		got <- message
		return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	svc.Start(ctx, eventService.Subscribe(0))
	event := &entities.Event{Type: constants.EventTypeTorrentCompleted, WorkerID: uuid.New(), TaskHash: "hash"}
	require.NoError(t, eventService.Record(t.Context(), event))
	select {
	case message := <-got:
		require.Equal(t, event.UUID, message.EventID)
	case <-time.After(2 * time.Second):
		t.Fatal("push consumer did not deliver the event")
	}
}

func TestDialRejectsLocalAddresses(t *testing.T) {
	conn, err := dialPublic(t.Context(), "tcp", "localhost:80")
	require.Error(t, err)
	require.Nil(t, conn)
	conn, err = dialPublic(t.Context(), "tcp", "invalid-address")
	require.Error(t, err)
	require.Nil(t, conn)
}

func TestPushFiltersSeparateErrorAndOtherStateTransitions(t *testing.T) {
	cases := []struct {
		kind      string
		eventType string
		from      string
		to        string
		want      bool
	}{
		{"added", constants.EventTypeTorrentAdded, "", "", true},
		{"removed", constants.EventTypeTorrentRemoved, "", "", true},
		{"state", constants.EventTypeTorrentStateChange, constants.TaskStatusError, constants.TaskStatusDownloading, true},
		{"state", constants.EventTypeTorrentStateChange, constants.TaskStatusDownloading, constants.TaskStatusError, false},
		{"error", constants.EventTypeTorrentStateChange, constants.TaskStatusDownloading, constants.TaskStatusError, true},
		{"error", constants.EventTypeTorrentStateChange, constants.TaskStatusError, constants.TaskStatusError, false},
		{"error", constants.EventTypeTorrentStateChange, constants.TaskStatusError, constants.TaskStatusDownloading, false},
	}
	for _, tt := range cases {
		t.Run(tt.kind+"/"+tt.from+"/"+tt.to, func(t *testing.T) {
			row := eventFilter(tt.kind)
			require.Equal(t, tt.kind, filterKind(row))
			event := &entities.Event{Type: tt.eventType, OldValue: tt.from, NewValue: tt.to}
			require.Equal(t, tt.want, match(row, event))
		})
	}
}

func TestInvalidStoredVAPIDKeyIsNotReplaced(t *testing.T) {
	_, db, cryptoService, _ := setup(t)
	require.NoError(t, db.DB.Model(&models.Settings{}).Where("id = ?", "system").
		Update("vapid_private_key", "corrupt-ciphertext").Error)

	svc, err := NewService(t.Context(), db, cryptoService, "https://gardarr.example.test")
	require.EqualError(t, err, "could not load stored VAPID key pair")
	require.Nil(t, svc)
	var stored models.Settings
	require.NoError(t, db.DB.Where("id = ?", "system").Take(&stored).Error)
	require.Equal(t, "corrupt-ciphertext", stored.VAPIDPrivateKey)
}
