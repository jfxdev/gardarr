package push_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	userRepo "github.com/jfxdev/gardarr/internal/repository/user"
	"github.com/jfxdev/gardarr/internal/routes/api/v1/auth"
	"github.com/jfxdev/gardarr/internal/routes/api/v1/push"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	pushService "github.com/jfxdev/gardarr/internal/services/push"
	"github.com/jfxdev/gardarr/internal/services/session"
	"github.com/jfxdev/gardarr/internal/services/settings"
	userService "github.com/jfxdev/gardarr/internal/services/user"
	"github.com/stretchr/testify/require"
)

func TestPushProfileAndLogout(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("APP_URL", "https://gardarr.example.test")
	db := database.SetupTestDBWithForeignKeys(t)
	require.NoError(t, settings.NewService(db).Initialize(t.Context()))
	cryptoSvc, err := crypto.NewCryptoService()
	require.NoError(t, err)
	svc, err := pushService.NewService(t.Context(), db, cryptoSvc, "https://gardarr.example.test")
	require.NoError(t, err)
	router := gin.New()
	v1 := router.Group("/v1")
	push.NewModule(v1, db, svc).Register()
	auth.NewModule(v1, db, nil).Register()

	sessions := session.NewService(db)
	makeSession := func(user uuid.UUID) *entities.Session {
		result, err := sessions.CreateSession(t.Context(), user, "user", "test", "127.0.0.1")
		require.NoError(t, err)
		return result
	}
	testPassword := uuid.NewString()
	users := userService.NewService(db)
	a, err := users.CreateUser(t.Context(), "a@example.test", testPassword)
	require.NoError(t, err)
	b, err := users.CreateUser(t.Context(), "b@example.test", testPassword)
	require.NoError(t, err)
	sa, home, sb := makeSession(a.UUID), makeSession(a.UUID), makeSession(b.UUID)

	call := func(method, path, body, token string, device *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://gardarr.example.test/v1"+path, strings.NewReader(body))
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "session_token", Value: token, HttpOnly: true, Secure: true})
		}
		if device != nil {
			req.AddCookie(device)
		}
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	requestBody := func(label string) string {
		t.Helper()
		key, err := ecdh.P256().GenerateKey(rand.Reader)
		require.NoError(t, err)
		input := pushService.Registration{Label: label, Locale: "en-US", Subscription: webpush.Subscription{
			Endpoint: "https://fcm.googleapis.com/fcm/send/" + label,
			Keys: webpush.Keys{
				P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
				Auth:   base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
			},
		}}
		data, err := json.Marshal(input)
		require.NoError(t, err)
		return string(data)
	}
	const profile = "/profile/push"
	device := func(label, token string) *http.Cookie {
		t.Helper()
		res := call(http.MethodPut, profile+"/devices/current", requestBody(label), token, nil)
		require.Equal(t, http.StatusNoContent, res.Code, res.Body.String())
		response := res.Result()
		defer response.Body.Close()
		cookies := response.Cookies()
		require.Len(t, cookies, 1)
		require.True(t, cookies[0].HttpOnly)
		require.True(t, cookies[0].Secure)
		return cookies[0]
	}
	list := func(token string, cookie *http.Cookie, count int) pushService.Config {
		t.Helper()
		res := call(http.MethodGet, profile, "", token, cookie)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		require.NotContains(t, res.Body.String(), "credentials")
		require.NotContains(t, res.Body.String(), "endpoint")
		require.NotContains(t, res.Body.String(), "private")
		var cfg pushService.Config
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &cfg))
		require.Len(t, cfg.Devices, count)
		return cfg
	}

	require.Equal(t, http.StatusUnauthorized, call(http.MethodGet, profile, "", "", nil).Code)
	require.Equal(t, http.StatusBadRequest, call(http.MethodPut, profile+"/devices/current", "{}", sa.Token, nil).Code)
	require.Equal(t, http.StatusBadRequest, call(http.MethodPut, profile+"/devices/current", "{", sa.Token, nil).Code)
	require.Equal(t, http.StatusBadRequest, call(http.MethodPatch, profile+"/devices/invalid", "{}", sa.Token, nil).Code)
	require.Equal(t, http.StatusBadRequest, call(http.MethodDelete, profile+"/devices/invalid", "", sa.Token, nil).Code)
	laptop := device("laptop", sa.Token)
	phone := device("phone", home.Token)
	other := device("other", sb.Token)
	cfg := list(sa.Token, laptop, 2)
	require.NotEmpty(t, cfg.PublicKey)
	require.Equal(t, http.StatusConflict,
		call(http.MethodPut, profile+"/devices/current", requestBody("phone"), sa.Token, laptop).Code)
	require.Equal(t, http.StatusConflict,
		call(http.MethodPut, profile+"/devices/current", requestBody("laptop"), sb.Token, nil).Code)
	var laptopID uuid.UUID
	for _, row := range cfg.Devices {
		if row.Current {
			laptopID = row.ID
		}
	}
	require.NotEqual(t, uuid.Nil, laptopID)
	require.NotEqual(t, laptop.Value, laptopID.String())
	laptopURL := profile + "/devices/" + laptopID.String()
	require.Equal(t, http.StatusBadRequest, call(http.MethodPatch, laptopURL, "{", sa.Token, laptop).Code)
	require.Equal(t, http.StatusNotFound,
		call(http.MethodPatch, laptopURL, `{"label":"Other account"}`, sb.Token, other).Code)
	require.Equal(t, http.StatusBadRequest,
		call(http.MethodPatch, laptopURL, `{"label":"Changed","events":["bad"]}`, sa.Token, laptop).Code)
	require.Equal(t, http.StatusNoContent,
		call(http.MethodPatch, laptopURL, `{"show_names":true}`, sa.Token, laptop).Code)
	cfg = list(sa.Token, laptop, 2)
	for _, row := range cfg.Devices {
		if row.Current {
			require.Equal(t, "laptop", row.Label)
			require.True(t, row.ShowNames)
		}
	}

	// A temporary storage failure must leave both the session and its push
	// subscription active so logout can be retried.
	require.NoError(t, db.DB.Exec(`CREATE TRIGGER block_push_delete BEFORE DELETE ON push_subscriptions
		BEGIN SELECT RAISE(ABORT, 'push storage unavailable'); END`).Error)
	require.Equal(t, http.StatusInternalServerError, call(http.MethodPost, "/auth/logout", "", sa.Token, laptop).Code)
	list(sa.Token, laptop, 2)
	require.Equal(t, http.StatusInternalServerError, call(http.MethodPost, "/auth/logout-all", "", home.Token, phone).Code)
	list(home.Token, phone, 2)
	require.Equal(t, http.StatusInternalServerError, call(http.MethodDelete, laptopURL, "", sa.Token, laptop).Code)
	require.NoError(t, db.DB.Exec("DROP TRIGGER block_push_delete").Error)

	owners := func(user uuid.UUID) int64 {
		t.Helper()
		var count int64
		require.NoError(t, db.DB.Model(&models.PushBrowser{}).Where("user_uuid = ?", user).Count(&count).Error)
		return count
	}
	require.Equal(t, int64(2), owners(a.UUID))
	require.Equal(t, http.StatusOK, call(http.MethodPost, "/auth/logout", "", sa.Token, laptop).Code)
	require.Equal(t, int64(1), owners(a.UUID))
	cfg = list(home.Token, phone, 1)
	require.True(t, cfg.Devices[0].Current)
	require.Equal(t, "phone", cfg.Devices[0].Label)
	_ = device("tablet", home.Token)
	require.Equal(t, http.StatusOK, call(http.MethodPost, "/auth/logout-all", "", home.Token, phone).Code)
	require.Zero(t, owners(a.UUID))
	aAfterLogout := makeSession(a.UUID)
	list(aAfterLogout.Token, nil, 0)
	cfg = list(sb.Token, other, 1)
	require.True(t, cfg.Devices[0].Current)

	require.Equal(t, http.StatusNoContent, call(http.MethodDelete, profile+"/devices/"+cfg.Devices[0].ID.String(), "", sb.Token, other).Code)
	list(sb.Token, other, 0)
	shared := device("shared-browser", aAfterLogout.Token)
	replacement := device("replacement", sb.Token)
	login := func(account *entities.User, previousToken string, cookie *http.Cookie) int {
		t.Helper()
		body, err := json.Marshal(map[string]string{"email": account.Email, "password": testPassword})
		require.NoError(t, err)
		return call(http.MethodPost, "/auth/login", string(body), previousToken, cookie).Code
	}
	require.Equal(t, http.StatusOK, login(a, "", shared))
	list(aAfterLogout.Token, shared, 1)
	require.Equal(t, http.StatusOK, login(b, "", shared))
	list(aAfterLogout.Token, shared, 0)
	// A still has an active session elsewhere. Its stale browser registration
	// cannot claim the browser even after the old push row has been deleted.
	require.Equal(t, http.StatusConflict,
		call(http.MethodPut, profile+"/devices/current", requestBody("shared-browser"), aAfterLogout.Token, shared).Code)
	list(aAfterLogout.Token, shared, 0)
	list(sb.Token, replacement, 1)

	// A browser switching accounts before its first activation has no push
	// cookie yet, so a stale request is stopped by revoking its old session.
	noDevice := makeSession(a.UUID)
	require.Equal(t, http.StatusOK, login(b, noDevice.Token, nil))
	require.Equal(t, http.StatusUnauthorized,
		call(http.MethodPut, profile+"/devices/current", requestBody("first-activation"), noDevice.Token, nil).Code)

	// A first registration can commit before its response sets the device
	// cookie. Logging in with only the old session still moves that browser.
	lateSession := makeSession(a.UUID)
	late := device("late-cookie", lateSession.Token)
	require.Equal(t, http.StatusOK, login(b, lateSession.Token, nil))
	list(aAfterLogout.Token, nil, 0)
	var lateOwner models.PushBrowser
	require.NoError(t, db.DB.Where("uuid = ?", late.Value).Take(&lateOwner).Error)
	require.Equal(t, b.UUID, lateOwner.UserUUID)

	require.NoError(t, userRepo.NewRepository(db).DeleteUser(t.Context(), b.UUID.String()))
	var count int64
	require.NoError(t, db.DB.Model(&models.EventFilter{}).Where("integration_type = ?", entities.EventFilterTypePush).Count(&count).Error)
	require.Zero(t, count)
}
