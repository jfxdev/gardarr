package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func scrape(t *testing.T, cfg Config, configure func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	NewModule(router, handler, cfg).Register()

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	if configure != nil {
		configure(req)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestMetricsAuth(t *testing.T) {
	tests := []struct {
		name      string
		cfg       Config
		configure func(*http.Request)
		wantCode  int
		wantAuth  string
	}{
		{
			name:     "no auth configured serves everyone",
			cfg:      Config{DisableAuth: true},
			wantCode: http.StatusOK,
		},
		{
			name:      "valid bearer token",
			cfg:       Config{Token: "s3cret"},
			configure: func(r *http.Request) { r.Header.Set("Authorization", "Bearer s3cret") },
			wantCode:  http.StatusOK,
		},
		{
			name:      "bearer scheme is case-insensitive",
			cfg:       Config{Token: "s3cret"},
			configure: func(r *http.Request) { r.Header.Set("Authorization", "bearer s3cret") },
			wantCode:  http.StatusOK,
		},
		{
			name:      "wrong bearer token",
			cfg:       Config{Token: "s3cret"},
			configure: func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") },
			wantCode:  http.StatusUnauthorized,
			wantAuth:  "Bearer",
		},
		{
			name:     "missing credentials with a token configured",
			cfg:      Config{Token: "s3cret"},
			wantCode: http.StatusUnauthorized,
			wantAuth: "Bearer",
		},
		{
			name:      "token is not accepted as a basic password",
			cfg:       Config{Token: "s3cret"},
			configure: func(r *http.Request) { r.SetBasicAuth("prometheus", "s3cret") },
			wantCode:  http.StatusUnauthorized,
			wantAuth:  "Bearer",
		},
		{
			name:      "valid basic credentials",
			cfg:       Config{Username: "prom", Password: "pw"},
			configure: func(r *http.Request) { r.SetBasicAuth("prom", "pw") },
			wantCode:  http.StatusOK,
		},
		{
			name:      "wrong basic password",
			cfg:       Config{Username: "prom", Password: "pw"},
			configure: func(r *http.Request) { r.SetBasicAuth("prom", "bad") },
			wantCode:  http.StatusUnauthorized,
			wantAuth:  `Basic realm="metrics"`,
		},
		{
			name:      "wrong basic username",
			cfg:       Config{Username: "prom", Password: "pw"},
			configure: func(r *http.Request) { r.SetBasicAuth("other", "pw") },
			wantCode:  http.StatusUnauthorized,
			wantAuth:  `Basic realm="metrics"`,
		},
		{
			name:     "missing basic credentials",
			cfg:      Config{Username: "prom", Password: "pw"},
			wantCode: http.StatusUnauthorized,
			wantAuth: `Basic realm="metrics"`,
		},
		{
			name:      "token and basic both configured: token works",
			cfg:       Config{Token: "s3cret", Username: "prom", Password: "pw"},
			configure: func(r *http.Request) { r.Header.Set("Authorization", "Bearer s3cret") },
			wantCode:  http.StatusOK,
		},
		{
			name:      "token and basic both configured: basic works",
			cfg:       Config{Token: "s3cret", Username: "prom", Password: "pw"},
			configure: func(r *http.Request) { r.SetBasicAuth("prom", "pw") },
			wantCode:  http.StatusOK,
		},
		{
			name:      "empty token configured never matches an empty bearer",
			cfg:       Config{Username: "prom", Password: "pw"},
			configure: func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") },
			wantCode:  http.StatusUnauthorized,
			wantAuth:  `Basic realm="metrics"`,
		},
		{
			name:      "other schemes are rejected",
			cfg:       Config{Token: "s3cret"},
			configure: func(r *http.Request) { r.Header.Set("Authorization", "Token s3cret") },
			wantCode:  http.StatusUnauthorized,
			wantAuth:  "Bearer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := scrape(t, tt.cfg, tt.configure)
			assert.Equal(t, tt.wantCode, rec.Code)
			assert.Equal(t, tt.wantAuth, rec.Header().Get("WWW-Authenticate"))
			if tt.wantCode == http.StatusOK {
				assert.Equal(t, "ok", rec.Body.String())
			} else {
				assert.Empty(t, rec.Body.String())
			}
		})
	}
}

func TestLoadConfig(t *testing.T) {
	resetEnv := func(t *testing.T) {
		for _, key := range []string{"METRICS_ENABLED", "METRICS_USERNAME", "METRICS_PASSWORD", "METRICS_TOKEN", "METRICS_DISABLE_AUTH", "METRICS_PER_TORRENT"} {
			t.Setenv(key, "")
		}
	}

	t.Run("disabled by default", func(t *testing.T) {
		resetEnv(t)
		t.Setenv("METRICS_TOKEN", "s3cret")
		assert.Nil(t, LoadConfig())
	})

	t.Run("enabled without any credential stays off", func(t *testing.T) {
		resetEnv(t)
		t.Setenv("METRICS_ENABLED", "true")
		assert.Nil(t, LoadConfig())
	})

	t.Run("a username alone is not enough", func(t *testing.T) {
		resetEnv(t)
		t.Setenv("METRICS_ENABLED", "true")
		t.Setenv("METRICS_USERNAME", "prom")
		assert.Nil(t, LoadConfig())
	})

	t.Run("token enables it", func(t *testing.T) {
		resetEnv(t)
		t.Setenv("METRICS_ENABLED", "true")
		t.Setenv("METRICS_TOKEN", "s3cret")
		cfg := LoadConfig()
		if assert.NotNil(t, cfg) {
			assert.Equal(t, "s3cret", cfg.Token)
			assert.False(t, cfg.PerTorrent)
		}
	})

	t.Run("basic credentials enable it", func(t *testing.T) {
		resetEnv(t)
		t.Setenv("METRICS_ENABLED", "true")
		t.Setenv("METRICS_USERNAME", "prom")
		t.Setenv("METRICS_PASSWORD", "pw")
		assert.NotNil(t, LoadConfig())
	})

	t.Run("disable auth enables it and per torrent is opt in", func(t *testing.T) {
		resetEnv(t)
		t.Setenv("METRICS_ENABLED", "true")
		t.Setenv("METRICS_DISABLE_AUTH", "true")
		t.Setenv("METRICS_PER_TORRENT", "true")
		cfg := LoadConfig()
		if assert.NotNil(t, cfg) {
			assert.True(t, cfg.DisableAuth)
			assert.True(t, cfg.PerTorrent)
		}
	})
}
