package rsssources

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	repo "github.com/jfxdev/gardarr/internal/repository/rsssource"
	"github.com/jfxdev/gardarr/internal/services/rsssource"
	"github.com/jfxdev/gardarr/internal/services/rsssource/reader"
)

func TestWriteErrorStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		err  error
		want int
	}{
		{repo.ErrNotFound, http.StatusNotFound},
		{repo.ErrRuleNotFound, http.StatusNotFound},
		{rsssource.ErrItemNotFound, http.StatusNotFound},
		{fmt.Errorf("%w: bad", rsssource.ErrInvalidInput), http.StatusUnprocessableEntity},
		{rsssource.ErrInvalidChoice, http.StatusUnprocessableEntity},
		{repo.ErrRuleExists, http.StatusConflict},
		{rsssource.ErrSourceDisabled, http.StatusConflict},
		{fmt.Errorf("%w \"abc\"", reader.ErrInvalidItemID), http.StatusUnprocessableEntity},
		{fmt.Errorf("wrapped: %w", reader.ErrUnavailable), http.StatusBadGateway},
		{errors.New("database is locked"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		writeError(ctx, tt.err)
		if recorder.Code != tt.want {
			t.Fatalf("writeError(%v) = %d, want %d", tt.err, recorder.Code, tt.want)
		}
	}
}
