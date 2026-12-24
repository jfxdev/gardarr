package mediamaid

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	cryptoService "github.com/jfxdev/gardarr/internal/services/crypto"
	mediamaidservice "github.com/jfxdev/gardarr/internal/services/mediamaid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const routeKey = "MTIzNDU2Nzg5MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTI="

func testModule(t *testing.T) *Module {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("ENCRYPTION_KEY", routeKey)
	crypto, err := cryptoService.NewCryptoService()
	require.NoError(t, err)
	db := database.SetupTestDB(t, &models.MediaMaidConfig{}, &models.TaskMetadata{})
	service := mediamaidservice.NewService(make(chan *entities.Event), db, crypto, nil, nil)
	return NewModule(gin.New().Group("/v1"), db, service)
}

func call(t *testing.T, handler gin.HandlerFunc, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	writer := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(writer)
	ctx.Request = httptest.NewRequest(method, "/", bytes.NewBufferString(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	handler(ctx)
	return writer
}

func TestGetReturnsDisabledDefaults(t *testing.T) {
	module := testModule(t)
	writer := call(t, module.get, http.MethodGet, "")
	require.Equal(t, http.StatusOK, writer.Code)
	assert.JSONEq(t, `{"enabled":false,"url":"","token_configured":false,"category_kinds":[],"path_mappings":[],"updated_at":"0001-01-01T00:00:00Z"}`, writer.Body.String())
}

func TestUpdateSavesSettingsWithoutLeakingToken(t *testing.T) {
	module := testModule(t)
	body := `{"enabled":true,"url":"http://media-maid:8080/","token":"super-secret-token","category_kinds":[{"category":"Movies","kind":"movie"}],"path_mappings":[{"from":"/downloads","to":"/data"}]}`

	writer := call(t, module.update, http.MethodPut, body)

	require.Equal(t, http.StatusOK, writer.Code, writer.Body.String())
	assert.NotContains(t, writer.Body.String(), "super-secret-token")
	assert.Contains(t, writer.Body.String(), `"token_configured":true`)
	assert.Contains(t, writer.Body.String(), `"url":"http://media-maid:8080"`)

	got := call(t, module.get, http.MethodGet, "")
	assert.NotContains(t, got.Body.String(), "super-secret-token")
	assert.Contains(t, got.Body.String(), `"category":"Movies"`)

	// A partial update keeps everything it did not send, token included.
	writer = call(t, module.update, http.MethodPut, `{"enabled":false}`)
	require.Equal(t, http.StatusOK, writer.Code)
	assert.Contains(t, writer.Body.String(), `"token_configured":true`)
	assert.Contains(t, writer.Body.String(), `"category":"Movies"`)
}

func TestUpdateRejectsInvalidInput(t *testing.T) {
	module := testModule(t)
	tests := []struct {
		name string
		body string
		want int
	}{
		{"malformed json", `{`, http.StatusBadRequest},
		{"enable without credentials", `{"enabled":true}`, http.StatusUnprocessableEntity},
		{"bad url", `{"url":"javascript:alert(1)"}`, http.StatusUnprocessableEntity},
		{"bad kind", `{"category_kinds":[{"category":"x","kind":"game"}]}`, http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, call(t, module.update, http.MethodPut, tt.body).Code)
		})
	}
}

func TestTestEndpoint(t *testing.T) {
	module := testModule(t)
	assert.Equal(t, http.StatusUnprocessableEntity, call(t, module.test, http.MethodPost, "").Code)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	save := func(token string) {
		body := `{"enabled":true,"url":"` + server.URL + `","token":"` + token + `"}`
		require.Equal(t, http.StatusOK, call(t, module.update, http.MethodPut, body).Code)
	}
	save("bad-token")
	writer := call(t, module.test, http.MethodPost, "")
	assert.Equal(t, http.StatusBadGateway, writer.Code)
	assert.Contains(t, writer.Body.String(), "unauthorized")

	save("good-token")
	writer = call(t, module.test, http.MethodPost, "")
	assert.Equal(t, http.StatusOK, writer.Code)
	assert.JSONEq(t, `{"success":true}`, writer.Body.String())
}
