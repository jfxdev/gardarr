// Package mcpserver exposes Gardarr's operational features (torrents, workers,
// tags, categories, events, RSS and bandwidth schedules) as an MCP server over
// Streamable HTTP. It never exposes administrative features such as users,
// settings, integrations or API tokens.
package mcpserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/middlewares"
	"github.com/jfxdev/gardarr/internal/services/bandwidthscheduler"
	"github.com/jfxdev/gardarr/internal/services/category"
	"github.com/jfxdev/gardarr/internal/services/cleanup"
	"github.com/jfxdev/gardarr/internal/services/events"
	"github.com/jfxdev/gardarr/internal/services/gluetun"
	"github.com/jfxdev/gardarr/internal/services/tag"
	task_metadata "github.com/jfxdev/gardarr/internal/services/task_metadata"
	"github.com/jfxdev/gardarr/internal/services/torrentmigration"
	"github.com/jfxdev/gardarr/internal/services/trackers"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
	"github.com/jfxdev/gardarr/pkg/logger"
	"github.com/jfxdev/gardarr/pkg/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const instructions = `Gardarr manages torrents across one or more qBittorrent instances ("workers").
Torrents are identified by worker_id (UUID) plus hash (info-hash). Use list_workers to discover
worker IDs and list_torrents to find torrents. Torrent metadata (title, description, cover) comes from
providers such as TGDB (games) and TMDB (movies, series): list_torrents has_metadata=false finds torrents
without it, search_metadata and set_metadata pick the right entry, update_metadata edits it by hand. list_tags and
list_categories show Gardarr's view; list_worker_tags and list_worker_categories show what exists inside one worker's
qBittorrent, by exact name. migrate_torrent moves a torrent to another worker over BitTorrent and get_migration
follows it. get_cleanup_config and simulate_cleanup show the share goals and disk guards that remove or pause
torrents on their own, and what the next round would do. Write tools are only listed when the API token
has the write scope; worker lifecycle tools additionally require an admin token owner.`

// maxRequestBodyBytes lets add_torrent receive a 5 MiB .torrent file: base64
// grows it by 4/3 (~6.7 MiB) and JSON-RPC adds a little more. The SDK default
// (4 MiB) would reject files above ~3 MiB before the tool's own size check.
const maxRequestBodyBytes = 8 << 20

var (
	errWriteScopeRequired = errors.New("this tool requires an API token with the write scope")
	errAdminRequired      = errors.New("this tool requires an API token owned by an administrator")
)

// Dependencies are the services the MCP tools operate on
type Dependencies struct {
	Workers    *workermanager.Service
	Scheduler  *bandwidthscheduler.Service
	Cleanup    *cleanup.Service
	Gluetun    *gluetun.Service
	Tags       *tag.Service
	Categories *category.Service
	Events     *events.Service
	Metadata   *task_metadata.Service
	Migrations *torrentmigration.Service
	Trackers   *trackers.Service
}

// Identity is the authenticated caller of an MCP request
type Identity struct {
	User  *entities.User
	Token *entities.APIToken
}

type access int

const (
	accessRead access = iota
	accessWrite
	accessAdmin
)

func (i Identity) allows(level access) error {
	if level >= accessWrite && !i.Token.AllowsWrite() {
		return errWriteScopeRequired
	}
	if level == accessAdmin && i.User.Role != "admin" {
		return errAdminRequired
	}
	return nil
}

// Server serves the MCP endpoint
type Server struct {
	deps    Dependencies
	schemas *mcp.SchemaCache
	handler http.Handler
}

type identityKey struct{}

// New creates the MCP server. A fresh mcp.Server is built per request with only
// the tools the caller may use, so read-only tokens never see write tools.
func New(deps Dependencies) *Server {
	s := &Server{deps: deps, schemas: &mcp.SchemaCache{}}
	s.handler = mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		identity, ok := r.Context().Value(identityKey{}).(Identity)
		if !ok {
			return nil
		}
		return s.Build(identity)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: maxRequestBodyBytes})
	return s
}

// GinHandler serves MCP requests. It must run after SessionMiddleware and
// RequireAPIToken, which authenticate the caller.
func (s *Server) GinHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		value, _ := c.Get(middlewares.UserContextKey)
		user, userOK := value.(*entities.User)
		token, tokenOK := middlewares.APITokenFromContext(c)
		if !userOK || !tokenOK {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "API token required"})
			c.Abort()
			return
		}

		ctx := context.WithValue(c.Request.Context(), identityKey{}, Identity{User: user, Token: token})
		s.handler.ServeHTTP(c.Writer, c.Request.WithContext(ctx))
	}
}

// Build creates an MCP server exposing the tools allowed for identity
func (s *Server) Build(identity Identity) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "gardarr",
		Title:   "Gardarr",
		Version: version.Version,
	}, &mcp.ServerOptions{
		Instructions: instructions,
		SchemaCache:  s.schemas,
	})

	r := &registry{server: server, identity: identity, deps: s.deps}
	registerWorkerTools(r)
	registerTorrentTools(r)
	registerMetadataTools(r)
	registerTagTools(r)
	registerCategoryTools(r)
	registerWorkerLabelTools(r)
	registerEventTools(r)
	registerRSSTools(r)
	registerScheduleTools(r)
	registerGluetunTools(r)
	registerMigrationTools(r)
	registerCleanupTools(r)
	return server
}

type registry struct {
	server   *mcp.Server
	identity Identity
	deps     Dependencies
}

// addTool registers a tool when the caller's scope and role allow it. The check
// is repeated on every call as defense in depth.
func addTool[In any](r *registry, level access, tool *mcp.Tool, handler func(context.Context, In) (any, error)) {
	if r.identity.allows(level) != nil {
		return
	}

	annotations := &mcp.ToolAnnotations{}
	if tool.Annotations != nil {
		annotations = tool.Annotations
	}
	annotations.ReadOnlyHint = level == accessRead
	tool.Annotations = annotations

	identity := r.identity
	mcp.AddTool(r.server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, input In) (*mcp.CallToolResult, any, error) {
		if err := identity.allows(level); err != nil {
			return nil, nil, err
		}
		if level != accessRead {
			logger.Info("mcp write tool called",
				"tool", tool.Name,
				"user", identity.User.Username,
				"token_prefix", identity.Token.Prefix,
			)
		}
		out, err := handler(ctx, input)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})
}

func destructive() *mcp.ToolAnnotations {
	yes := true
	return &mcp.ToolAnnotations{DestructiveHint: &yes}
}

func nonDestructive() *mcp.ToolAnnotations {
	no := false
	return &mcp.ToolAnnotations{DestructiveHint: &no}
}

// validate applies the same binding rules the REST handlers use
func validate(v any) error {
	return binding.Validator.ValidateStruct(v)
}

// noInput is the argument type of tools that take no parameters
type noInput struct{}

// message is the result of tools that return no data
type message struct {
	Message string `json:"message"`
}

func ok(text string) (any, error) {
	return message{Message: text}, nil
}
