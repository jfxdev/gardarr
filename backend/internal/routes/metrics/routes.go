package metrics

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jfxdev/gardarr/pkg/env"
	"github.com/jfxdev/gardarr/pkg/logger"
)

// Config is the /metrics endpoint configuration read from the environment.
type Config struct {
	// Username and Password enable HTTP Basic auth.
	Username string
	Password string
	// Token enables "Authorization: Bearer <token>" auth. It is separate from
	// Gardarr API tokens and grants access to /metrics only.
	Token string
	// DisableAuth serves /metrics to anyone who can reach it.
	DisableAuth bool
	// PerTorrent adds the per-torrent gardarr_task_* series.
	PerTorrent bool
}

// LoadConfig reads the METRICS_* variables. It returns nil when the endpoint
// is disabled, or enabled without any way to authenticate (and without
// METRICS_DISABLE_AUTH), in which case it logs why.
func LoadConfig() *Config {
	if !env.Get("METRICS_ENABLED").Default(false).ValueBool() {
		return nil
	}

	cfg := &Config{
		Username:    env.Get("METRICS_USERNAME").Value(),
		Password:    env.Get("METRICS_PASSWORD").Value(),
		Token:       env.Get("METRICS_TOKEN").Value(),
		DisableAuth: env.Get("METRICS_DISABLE_AUTH").Default(false).ValueBool(),
		PerTorrent:  env.Get("METRICS_PER_TORRENT").Default(false).ValueBool(),
	}

	if !cfg.DisableAuth && !cfg.hasBasic() && cfg.Token == "" {
		logger.Warn("METRICS_ENABLED is set but /metrics stays off: set METRICS_TOKEN, or METRICS_USERNAME and METRICS_PASSWORD, or METRICS_DISABLE_AUTH=true")
		return nil
	}
	return cfg
}

func (c *Config) hasBasic() bool {
	return c.Username != "" && c.Password != ""
}

// Module registers the /metrics endpoint.
type Module struct {
	router  *gin.Engine
	handler http.Handler
	cfg     Config
}

// NewModule creates the module that serves handler at /metrics under cfg's
// authentication.
func NewModule(router *gin.Engine, handler http.Handler, cfg Config) *Module {
	return &Module{router: router, handler: handler, cfg: cfg}
}

// Register registers the /metrics endpoint.
func (m *Module) Register() {
	if m.cfg.DisableAuth {
		m.router.GET("/metrics", gin.WrapH(m.handler))
		return
	}
	m.router.GET("/metrics", m.authenticate(), gin.WrapH(m.handler))
}

// authenticate accepts the bearer token or the Basic credentials, whichever
// are configured.
func (m *Module) authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		if m.authorized(c.Request) {
			c.Next()
			return
		}
		if m.cfg.hasBasic() {
			c.Header("WWW-Authenticate", `Basic realm="metrics"`)
		} else {
			c.Header("WWW-Authenticate", "Bearer")
		}
		c.AbortWithStatus(http.StatusUnauthorized)
	}
}

func (m *Module) authorized(r *http.Request) bool {
	if m.cfg.Token != "" {
		if got, ok := bearerToken(r); ok && secureEqual(got, m.cfg.Token) {
			return true
		}
	}
	if m.cfg.hasBasic() {
		user, pass, ok := r.BasicAuth()
		// Evaluate both comparisons so a wrong username takes as long as a
		// wrong password.
		userOK := secureEqual(user, m.cfg.Username)
		passOK := secureEqual(pass, m.cfg.Password)
		if ok && userOK && passOK {
			return true
		}
	}
	return false
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, token, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	return strings.TrimSpace(token), true
}

// secureEqual compares in constant time regardless of the lengths: both sides
// are hashed first, so the length of the secret is not leaked either.
func secureEqual(a, b string) bool {
	ha, hb := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}
