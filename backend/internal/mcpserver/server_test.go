package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/middlewares"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/services/apitoken"
	"github.com/jfxdev/gardarr/internal/services/category"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identity(role, scope string) Identity {
	return Identity{
		User:  &entities.User{UUID: uuid.New(), Username: "tester", Role: role},
		Token: &entities.APIToken{UUID: uuid.New(), Prefix: "gdr_test", Scope: scope},
	}
}

func connect(t *testing.T, s *Server, id Identity) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := s.Build(id).Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func toolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	result, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	names := make([]string, len(result.Tools))
	for i, tool := range result.Tools {
		names[i] = tool.Name
	}
	return names
}

func TestToolVisibilityFollowsScopeAndRole(t *testing.T) {
	s := New(Dependencies{})

	tests := []struct {
		name       string
		identity   Identity
		present    []string
		notPresent []string
	}{
		{
			name:       "read token sees only read tools",
			identity:   identity("admin", entities.APITokenScopeRead),
			present:    []string{"list_workers", "list_torrents", "get_torrent", "list_tags", "list_events", "list_schedules", "get_metadata", "search_metadata", "get_migration", "list_migrations", "get_cleanup_config", "simulate_cleanup", "list_torrent_issues", "get_tracker_health"},
			notPresent: []string{"set_issue_detection", "set_cleanup_rule", "set_disk_guard", "reinforce_torrent_trackers", "resolve_dead_tracker", "add_torrent", "torrent_action", "delete_torrents", "create_tag", "create_worker", "delete_worker", "set_metadata", "refresh_metadata", "update_metadata", "migrate_torrent", "cancel_migration", "resume_migration"},
		},
		{
			name:       "user write token has no admin tools",
			identity:   identity("user", entities.APITokenScopeWrite),
			present:    []string{"list_torrents", "add_torrent", "torrent_action", "delete_torrents", "create_tag", "create_category", "create_schedule", "set_metadata", "refresh_metadata", "update_metadata", "migrate_torrent", "cancel_migration", "resume_migration"},
			notPresent: []string{"create_worker", "update_worker", "delete_worker", "set_worker_speed_limits", "set_worker_active_limits", "ban_peer", "set_cleanup_rule", "delete_cleanup_rule", "set_cleanup_protect_tags", "set_disk_guard", "delete_disk_guard", "set_issue_detection"},
		},
		{
			name:     "admin write token sees worker lifecycle tools",
			identity: identity("admin", entities.APITokenScopeWrite),
			present:  []string{"create_worker", "update_worker", "delete_worker", "set_worker_speed_limits", "ban_peer", "add_torrent", "set_cleanup_rule", "delete_cleanup_rule", "set_cleanup_protect_tags", "set_disk_guard", "delete_disk_guard"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			names := toolNames(t, connect(t, s, tt.identity))
			for _, name := range tt.present {
				assert.Contains(t, names, name)
			}
			for _, name := range tt.notPresent {
				assert.NotContains(t, names, name)
			}
			for _, forbidden := range []string{"list_users", "create_user", "update_settings", "create_api_token"} {
				assert.NotContains(t, names, forbidden)
			}
		})
	}
}

func TestReadToolsAreAnnotatedReadOnly(t *testing.T) {
	session := connect(t, New(Dependencies{}), identity("admin", entities.APITokenScopeWrite))
	result, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)

	for _, tool := range result.Tools {
		readOnly := strings.HasPrefix(tool.Name, "list_") || strings.HasPrefix(tool.Name, "get_") || strings.HasPrefix(tool.Name, "search_") || strings.HasPrefix(tool.Name, "simulate_")
		require.NotNil(t, tool.Annotations, tool.Name)
		assert.Equal(t, readOnly, tool.Annotations.ReadOnlyHint, tool.Name)
	}
}

func TestIdentityAllows(t *testing.T) {
	assert.NoError(t, identity("user", "read").allows(accessRead))
	assert.ErrorIs(t, identity("admin", "read").allows(accessWrite), errWriteScopeRequired)
	assert.ErrorIs(t, identity("admin", "read").allows(accessAdmin), errWriteScopeRequired)
	assert.NoError(t, identity("user", "write").allows(accessWrite))
	assert.ErrorIs(t, identity("user", "write").allows(accessAdmin), errAdminRequired)
	assert.NoError(t, identity("admin", "write").allows(accessAdmin))
}

func TestToolCalls(t *testing.T) {
	db := database.SetupTestDB(t, &models.Category{}, &models.Worker{})
	categories := category.NewService(db)
	_, err := categories.CreateCategory(context.Background(), entities.Category{Name: "movies", MetadataSource: "none", ReleaseType: "movie"})
	require.NoError(t, err)

	session := connect(t, New(Dependencies{Categories: categories}), identity("user", entities.APITokenScopeWrite))
	ctx := context.Background()

	t.Run("list_categories returns structured data", func(t *testing.T) {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_categories"})
		require.NoError(t, err)
		require.False(t, result.IsError)

		raw, err := json.Marshal(result.StructuredContent)
		require.NoError(t, err)
		var payload struct {
			Categories []models.CategoryResponse `json:"categories"`
		}
		require.NoError(t, json.Unmarshal(raw, &payload))
		require.Len(t, payload.Categories, 1)
		assert.Equal(t, "movies", payload.Categories[0].Name)
	})

	t.Run("add_torrent requires exactly one source", func(t *testing.T) {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "add_torrent",
			Arguments: map[string]any{"worker_id": uuid.NewString()},
		})
		require.NoError(t, err)
		assert.True(t, result.IsError)
	})

	t.Run("torrent_action refuses delete", func(t *testing.T) {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: "torrent_action",
			Arguments: map[string]any{
				"action": "delete",
				"items":  []map[string]any{{"worker_id": uuid.NewString(), "hash": "abc"}},
			},
		})
		require.NoError(t, err)
		assert.True(t, result.IsError)
	})
}

type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(req)
}

func TestHTTPEndpointWithAPIToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := database.SetupTestDB(t, &models.User{}, &models.Session{}, &models.APIToken{}, &models.Category{})

	newToken := func(role, scope string) string {
		userUUID := uuid.New()
		require.NoError(t, db.DB.Create(&models.User{
			UUID: userUUID, Username: role + "-" + userUUID.String()[:8], Email: userUUID.String() + "@example.com",
			PasswordHash: "hash", Salt: "salt", Role: role,
		}).Error)
		plaintext, _, err := apitoken.NewService(db).Create(context.Background(), userUUID, "mcp", scope, time.Now().UTC().AddDate(0, 0, 7).Format("2006-01-02"))
		require.NoError(t, err)
		return plaintext
	}

	router := gin.New()
	s := New(Dependencies{Categories: category.NewService(db)})
	router.Any(middlewares.MCPPath, middlewares.SessionMiddleware(db), middlewares.RequireAPIToken(), s.GinHandler())
	server := httptest.NewServer(router)
	defer server.Close()

	listTools := func(token string) ([]string, error) {
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
		session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
			Endpoint:   server.URL + middlewares.MCPPath,
			HTTPClient: &http.Client{Transport: bearerTransport{token: token, base: http.DefaultTransport}},
		}, nil)
		if err != nil {
			return nil, err
		}
		defer session.Close()
		return toolNames(t, session), nil
	}

	readTools, err := listTools(newToken("user", "read"))
	require.NoError(t, err)
	assert.Contains(t, readTools, "list_torrents")
	assert.False(t, slices.Contains(readTools, "add_torrent"))

	writeTools, err := listTools(newToken("user", "write"))
	require.NoError(t, err)
	assert.Contains(t, writeTools, "add_torrent")
	assert.NotContains(t, writeTools, "create_worker")

	_, err = listTools(apitoken.TokenPrefix + "invalid")
	assert.Error(t, err)
}

func TestEmbeddedInputFieldsAreFlattened(t *testing.T) {
	session := connect(t, New(Dependencies{}), identity("user", entities.APITokenScopeWrite))
	result, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)

	for _, tool := range result.Tools {
		if tool.Name != "set_torrent_location" && tool.Name != "update_schedule" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		require.NoError(t, err)
		var schema struct {
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
		}
		require.NoError(t, json.Unmarshal(raw, &schema))
		assert.Contains(t, schema.Properties, "worker_id", tool.Name)
		assert.Contains(t, schema.Required, "worker_id", tool.Name)
	}
}

func TestHTTPEndpointAcceptsTorrentSizedPayloads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := database.SetupTestDB(t, &models.User{}, &models.Session{}, &models.APIToken{})
	userUUID := uuid.New()
	require.NoError(t, db.DB.Create(&models.User{
		UUID: userUUID, Username: "big", Email: "big@example.com", PasswordHash: "hash", Salt: "salt", Role: "user",
	}).Error)
	token, _, err := apitoken.NewService(db).Create(context.Background(), userUUID, "mcp", "write", time.Now().UTC().AddDate(0, 0, 7).Format("2006-01-02"))
	require.NoError(t, err)

	router := gin.New()
	router.Any(middlewares.MCPPath, middlewares.SessionMiddleware(db), middlewares.RequireAPIToken(), New(Dependencies{}).GinHandler())

	post := func(payloadBytes int) int {
		// A base64 .torrent of this size inside an otherwise ordinary tools/call
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"unknown_tool","arguments":{"torrent_file_base64":"` +
			strings.Repeat("A", payloadBytes) + `"}}}`
		req := httptest.NewRequest(http.MethodPost, middlewares.MCPPath, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}

	fiveMiBAsBase64 := (5 << 20) * 4 / 3
	assert.NotEqual(t, http.StatusRequestEntityTooLarge, post(fiveMiBAsBase64), "a 5 MiB .torrent must reach the tool")
	assert.Equal(t, http.StatusRequestEntityTooLarge, post(maxRequestBodyBytes+1))
}

func TestGinHandlerRejectsRequestsWithoutTokenIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST(middlewares.MCPPath, func(c *gin.Context) {
		// A session user without an API token must not reach the MCP server
		c.Set(middlewares.UserContextKey, &entities.User{UUID: uuid.New(), Role: "admin"})
		c.Next()
	}, New(Dependencies{}).GinHandler())

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, middlewares.MCPPath, strings.NewReader("{}")))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}
