package service

import (
	"net/http"
	"os"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/pkg/env"
	"github.com/stretchr/testify/assert"
)

func TestStandaloneModeDetection(t *testing.T) {
	// Test with APP_MODE=standalone
	os.Setenv(constants.AppModeEnv, "standalone")
	defer os.Unsetenv(constants.AppModeEnv)

	appMode := env.Get(constants.AppModeEnv).Value()
	isStandalone := appMode == "standalone"

	assert.True(t, isStandalone, "Should detect standalone mode when APP_MODE=standalone")
}

func TestNormalModeDetection(t *testing.T) {
	// Test with APP_MODE not set to standalone
	os.Setenv(constants.AppModeEnv, "normal")
	defer os.Unsetenv(constants.AppModeEnv)

	appMode := env.Get(constants.AppModeEnv).Value()
	isStandalone := appMode == "standalone"

	assert.False(t, isStandalone, "Should not detect standalone mode when APP_MODE is not 'standalone'")
}

func TestStandaloneModeUnset(t *testing.T) {
	// Test with APP_MODE not set at all
	os.Unsetenv(constants.AppModeEnv)

	appMode := env.Get(constants.AppModeEnv).Value()
	isStandalone := appMode == "standalone"

	assert.False(t, isStandalone, "Should not detect standalone mode when APP_MODE is not set")
}

func TestRegisterMCPRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name     string
		disabled string
		want     bool
	}{
		{name: "enabled by default", disabled: "", want: true},
		{name: "explicitly kept enabled", disabled: "false", want: true},
		{name: "opt-out", disabled: "true", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(constants.MCPDisabledEnv, tt.disabled)
			router := gin.New()

			registered := registerMCPRoute(router.Group("/v1"), routeDependencies{})

			assert.Equal(t, tt.want, registered)
			found := false
			for _, route := range router.Routes() {
				if route.Path == "/v1/mcp" && route.Method == http.MethodPost {
					found = true
				}
			}
			assert.Equal(t, tt.want, found)
		})
	}
}
