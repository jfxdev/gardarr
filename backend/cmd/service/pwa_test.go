package service

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/internal/services/push"
	"github.com/jfxdev/gardarr/internal/services/settings"
	"github.com/stretchr/testify/require"
)

func TestPWARoutesUseStaticAssetsInsteadOfTheSPAFallback(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv(constants.TorrentImageUploadDirEnv, t.TempDir())
	t.Setenv(constants.MCPDisabledEnv, "true")
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Join("web", "pwa", "v2"), 0755))
	for asset, body := range map[string]string{
		"index.html":              "<h1>Gardarr</h1>",
		"sw.js":                   "/* Gardarr SW */",
		"manifest.json":           `{"name":"Gardarr"}`,
		"logo.ico":                "favicon",
		"pwa/v2/notification.png": "notification",
	} {
		require.NoError(t, os.WriteFile(filepath.Join("web", asset), []byte(body), 0600))
	}

	db := database.SetupTestDBWithForeignKeys(t)
	require.NoError(t, settings.NewService(db).Initialize(t.Context()))
	cryptoService, err := crypto.NewCryptoService()
	require.NoError(t, err)
	pushService, err := push.NewService(t.Context(), db, cryptoService, "https://gardarr.example.test")
	require.NoError(t, err)

	oldRouter := router
	router = gin.New()
	t.Cleanup(func() { router = oldRouter })
	require.NoError(t, setRoutes(routeDependencies{db: db, push: pushService}, nil))

	cases := []struct {
		name, method, path, mime, body string
		status                         int
	}{
		{"service worker", http.MethodGet, "/sw.js?v=5", "text/javascript; charset=utf-8", "/* Gardarr SW */", http.StatusOK},
		{"manifest", http.MethodGet, "/manifest.json", "application/manifest+json", `{"name":"Gardarr"}`, http.StatusOK},
		{"favicon HEAD", http.MethodHead, "/logo.ico?v=2", "image/x-icon", "", http.StatusOK},
		{"notification icon", http.MethodGet, "/pwa/v2/notification.png", "image/png", "notification", http.StatusOK},
		{"missing icon", http.MethodGet, "/pwa/v2/no-such-icon.png", "", "404 page not found", http.StatusNotFound},
		{"torrent deep link", http.MethodGet, "/torrents?event=abcd", "text/html; charset=utf-8", "<h1>Gardarr</h1>", http.StatusOK},
		{"push requires a session", http.MethodGet, "/v1/profile/push", "application/json; charset=utf-8", `{"error":"Authentication required"}`, http.StatusUnauthorized},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			res := httptest.NewRecorder()
			router.ServeHTTP(res, httptest.NewRequest(tt.method, tt.path, nil))

			require.Equal(t, tt.status, res.Code)
			require.Equal(t, tt.body, res.Body.String())
			if tt.mime != "" {
				require.Equal(t, tt.mime, res.Header().Get("Content-Type"))
			}
			if tt.status == http.StatusOK && tt.name != "torrent deep link" {
				require.Equal(t, "no-cache", res.Header().Get("Cache-Control"))
			}
		})
	}
}
