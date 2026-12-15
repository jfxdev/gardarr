package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// statefulTorrents is a qBittorrent torrent list that the action endpoints
// change, so tools that read torrents back see the effect of their writes.
type statefulTorrents struct {
	mu       sync.Mutex
	torrents []map[string]any
	// ignored lists actions qBittorrent accepts without changing anything
	ignored []string
}

func newStatefulTorrents() *statefulTorrents {
	torrent := func(hash, name, state, category, tags string) map[string]any {
		return map[string]any{"hash": hash, "name": name, "magnet_uri": "magnet:?xt=urn:btih:" + hash, "state": state,
			"category": category, "tags": tags, "size": 100, "progress": 1, "added_on": 1700000000}
	}
	return &statefulTorrents{torrents: []map[string]any{
		torrent("aaa", "Alpha", "uploading", "games", ""),
		torrent("bbb", "Bravo", "stalledUP", "games", "seed"),
		torrent("ccc", "Charlie", "stoppedUP", "games", "quality::4k"),
		torrent("ddd", "Delta", "uploading", "movies", ""),
	}}
}

func (s *statefulTorrents) handlers() map[string]http.HandlerFunc {
	each := func(change func(r *http.Request, torrent map[string]any)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			s.mu.Lock()
			defer s.mu.Unlock()
			if slices.Contains(s.ignored, r.URL.Path) {
				_, _ = w.Write([]byte("Ok."))
				return
			}
			hashes := strings.Split(r.PostForm.Get("hashes"), "|")
			for _, torrent := range s.torrents {
				if slices.Contains(hashes, torrent["hash"].(string)) {
					change(r, torrent)
				}
			}
			_, _ = w.Write([]byte("Ok."))
		}
	}
	setState := func(state string) http.HandlerFunc {
		return each(func(_ *http.Request, torrent map[string]any) { torrent["state"] = state })
	}
	return map[string]http.HandlerFunc{
		"/api/v2/torrents/info": func(w http.ResponseWriter, _ *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			_ = json.NewEncoder(w).Encode(s.torrents)
		},
		"/api/v2/torrents/stop":  setState("stoppedUP"),
		"/api/v2/torrents/start": setState("uploading"),
		"/api/v2/torrents/setCategory": func(w http.ResponseWriter, r *http.Request) {
			if r.FormValue("category") == "missing" {
				http.Error(w, "Incorrect category name", http.StatusConflict)
				return
			}
			each(func(r *http.Request, torrent map[string]any) { torrent["category"] = r.PostForm.Get("category") })(w, r)
		},
		"/api/v2/torrents/addTags": each(func(r *http.Request, torrent map[string]any) {
			torrent["tags"] = applyTagRequest(r, torrent["tags"].(string))
		}),
		"/api/v2/torrents/removeTags": each(func(r *http.Request, torrent map[string]any) {
			torrent["tags"] = applyTagRequest(r, torrent["tags"].(string))
		}),
		"/api/v2/torrents/rename": func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			r.PostForm.Set("hashes", r.PostForm.Get("hash"))
			each(func(r *http.Request, torrent map[string]any) { torrent["name"] = r.PostForm.Get("name") })(w, r)
		},
		"/api/v2/torrents/delete": func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			s.mu.Lock()
			defer s.mu.Unlock()
			hashes := strings.Split(r.PostForm.Get("hashes"), "|")
			s.torrents = slices.DeleteFunc(s.torrents, func(torrent map[string]any) bool {
				return slices.Contains(hashes, torrent["hash"].(string))
			})
			_, _ = w.Write([]byte("Ok."))
		},
	}
}

func (s *statefulTorrents) get(hash string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, torrent := range s.torrents {
		if torrent["hash"] == hash {
			return torrent
		}
	}
	return nil
}

func (s *statefulTorrents) ignore(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ignored = append(s.ignored, path)
}

func newBulkFixture(t *testing.T) (*fixture, *statefulTorrents) {
	t.Helper()
	state := newStatefulTorrents()
	return newFixtureWithQBittorrent(t, newFakeQBittorrent(t, state.handlers())), state
}

// bulkReply decodes a bulk result and indexes its results by hash
type bulkReply struct {
	bulkResult
	byHash map[string]bulkOutcome
}

func callBulk(t *testing.T, call func(name string, args map[string]any) string, name string, args map[string]any) bulkReply {
	t.Helper()
	var reply bulkReply
	require.NoError(t, json.Unmarshal([]byte(call(name, args)), &reply.bulkResult))
	reply.byHash = map[string]bulkOutcome{}
	for _, outcome := range reply.Results {
		reply.byHash[outcome.Hash] = outcome
	}
	return reply
}

func hashesOf(reply bulkReply) []string {
	hashes := []string{}
	for _, outcome := range reply.Results {
		hashes = append(hashes, outcome.Hash)
	}
	return hashes
}

func TestBulkActionsByFilter(t *testing.T) {
	f, state := newBulkFixture(t)
	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))
	call := func(name string, args map[string]any) string {
		result, text := callTool(t, session, name, args)
		require.False(t, result.IsError, text)
		return text
	}
	games := map[string]any{"worker_id": f.workerID, "category": "games", "without_tag": "seed"}

	t.Run("dry run reports without changing anything", func(t *testing.T) {
		before := f.qbt.called("/api/v2/torrents/addTags")
		reply := callBulk(t, call, "torrent_action", map[string]any{
			"action": "add_tags", "tags": []string{"archive", "quality::1080p"}, "filter": games, "dry_run": true,
		})
		assert.True(t, reply.DryRun)
		require.NotNil(t, reply.Scope)
		assert.Equal(t, f.workerID, reply.Scope.WorkerID)
		assert.Equal(t, 2, reply.Matched)
		assert.ElementsMatch(t, []string{"aaa", "ccc"}, hashesOf(reply))
		assert.Equal(t, outcomeWouldApply, reply.byHash["aaa"].Status)
		assert.Equal(t, "Alpha", reply.byHash["aaa"].Name)
		assert.Equal(t, "add tags: archive, quality::1080p", reply.byHash["aaa"].Effect)
		assert.Equal(t, "add tags: archive, quality::1080p; remove tags of the same scope: quality::4k", reply.byHash["ccc"].Effect)
		assert.Equal(t, map[string]int{outcomeWouldApply: 2}, reply.Counts)
		assert.Zero(t, reply.Succeeded)
		assert.Equal(t, before, f.qbt.called("/api/v2/torrents/addTags"))
		assert.Equal(t, "", state.get("aaa")["tags"])
	})

	t.Run("add_tags on the filtered torrents", func(t *testing.T) {
		reply := callBulk(t, call, "torrent_action", map[string]any{"action": "add_tags", "tags": []string{"archive"}, "filter": games})
		assert.False(t, reply.DryRun)
		assert.Equal(t, 2, reply.Matched)
		assert.Equal(t, 2, reply.Succeeded)
		assert.Equal(t, map[string]int{outcomeSucceeded: 2}, reply.Counts)
		require.NotNil(t, reply.byHash["ccc"].Torrent)
		assert.Equal(t, []string{"quality::4k", "archive"}, reply.byHash["ccc"].Torrent.Tags)
		assert.Equal(t, "STOPPED_UPLOAD", reply.byHash["ccc"].Torrent.State)
		assert.Equal(t, "seed", state.get("bbb")["tags"])
		assert.Equal(t, "", state.get("ddd")["tags"])
	})

	t.Run("dry run marks torrents the action leaves unchanged", func(t *testing.T) {
		reply := callBulk(t, call, "torrent_action", map[string]any{
			"action": "stop", "filter": map[string]any{"worker_id": f.workerID, "category": "games"}, "dry_run": true,
		})
		assert.Equal(t, outcomeUnchanged, reply.byHash["ccc"].Status)
		assert.Equal(t, "already stopped", reply.byHash["ccc"].Reason)
		assert.Equal(t, outcomeWouldApply, reply.byHash["aaa"].Status)
		assert.Equal(t, map[string]int{outcomeWouldApply: 2, outcomeUnchanged: 1}, reply.Counts)
	})

	t.Run("stop reports the state read back", func(t *testing.T) {
		reply := callBulk(t, call, "torrent_action", map[string]any{
			"action": "stop", "filter": map[string]any{"worker_id": f.workerID, "states": []string{"uploading", "stalled_upload"}},
		})
		assert.ElementsMatch(t, []string{"aaa", "bbb", "ddd"}, hashesOf(reply))
		for _, outcome := range reply.Results {
			assert.Equal(t, outcomeSucceeded, outcome.Status, outcome.Hash)
			assert.Equal(t, "STOPPED_UPLOAD", outcome.Torrent.State, outcome.Hash)
		}
	})

	t.Run("start an effect qBittorrent has not applied yet is sent", func(t *testing.T) {
		state.ignore("/api/v2/torrents/start")
		reply := callBulk(t, call, "torrent_action", map[string]any{
			"action": "start", "filter": map[string]any{"worker_id": f.workerID, "category": "movies"},
		})
		assert.Equal(t, outcomeSent, reply.byHash["ddd"].Status)
		assert.Contains(t, reply.byHash["ddd"].Reason, "STOPPED_UPLOAD")
		assert.Equal(t, 1, reply.Succeeded)
	})

	t.Run("unverifiable actions are sent", func(t *testing.T) {
		reply := callBulk(t, call, "torrent_action", map[string]any{
			"action": "force_reannounce", "filter": map[string]any{"worker_id": f.workerID, "category": "movies"},
		})
		assert.Equal(t, outcomeSent, reply.byHash["ddd"].Status)
		assert.Equal(t, "force reannounce", reply.byHash["ddd"].Effect)
	})

	t.Run("a refused category fails every torrent of the worker", func(t *testing.T) {
		reply := callBulk(t, call, "torrent_action", map[string]any{
			"action": "set_category", "category": "missing", "filter": map[string]any{"worker_id": f.workerID, "tag": "archive"},
		})
		assert.Equal(t, map[string]int{outcomeFailed: 2}, reply.Counts)
		assert.Contains(t, reply.Failed[f.workerID], "409")
		assert.Contains(t, reply.byHash["aaa"].Reason, "409")
		assert.Equal(t, "games", state.get("aaa")["category"])
	})

	t.Run("filter matching nothing", func(t *testing.T) {
		reply := callBulk(t, call, "torrent_action", map[string]any{
			"action": "stop", "filter": map[string]any{"worker_id": f.workerID, "category": "none"},
		})
		assert.Zero(t, reply.Matched)
		assert.Empty(t, reply.Results)
	})

	t.Run("delete dry run then delete", func(t *testing.T) {
		filter := map[string]any{"worker_id": f.workerID, "category": "movies"}
		reply := callBulk(t, call, "delete_torrents", map[string]any{"filter": filter, "delete_files": true, "dry_run": true})
		assert.Equal(t, []string{"ddd"}, hashesOf(reply))
		assert.Equal(t, "remove the torrent and delete its files", reply.byHash["ddd"].Effect)
		assert.Equal(t, "Delta", reply.byHash["ddd"].Name)
		assert.Zero(t, f.qbt.called("/api/v2/torrents/delete"))
		require.NotNil(t, state.get("ddd"))

		reply = callBulk(t, call, "delete_torrents", map[string]any{"filter": filter})
		assert.Equal(t, outcomeSucceeded, reply.byHash["ddd"].Status)
		assert.Equal(t, "remove the torrent, keep its files", reply.byHash["ddd"].Effect)
		assert.Nil(t, reply.byHash["ddd"].Torrent)
		assert.Nil(t, state.get("ddd"))
	})

	runCalls(t, session, []toolCall{
		{name: "torrent_action", args: map[string]any{"action": "stop"}, wantErr: "exactly one of items or filter"},
		{name: "torrent_action", args: map[string]any{
			"action": "stop", "filter": games, "items": []any{map[string]any{"worker_id": f.workerID, "hash": "aaa"}},
		}, wantErr: "exactly one of items or filter"},
		{name: "torrent_action", args: map[string]any{"action": "stop", "filter": map[string]any{"category": "games"}}, wantErr: "worker_id"},
		{name: "torrent_action", args: map[string]any{"action": "stop", "filter": map[string]any{"worker_id": "", "category": "games"}}, wantErr: "filter.worker_id"},
		{name: "torrent_action", args: map[string]any{"action": "stop", "filter": map[string]any{"worker_id": f.workerID}}, wantErr: "at least one criterion"},
		{name: "torrent_action", args: map[string]any{"action": "stop", "filter": map[string]any{"worker_id": "nope", "category": "games"}}, wantErr: "WorkerID"},
		// invalid arguments fail a dry run too
		{name: "torrent_action", args: map[string]any{"action": "add_tags", "filter": games, "dry_run": true}, wantErr: "tags are required"},
		{name: "torrent_action", args: map[string]any{"action": "add_tags", "tags": []string{" "}, "filter": games, "dry_run": true}, wantErr: "tags are required"},
		{name: "torrent_action", args: map[string]any{"action": "set_category", "filter": games, "dry_run": true}, wantErr: "category is required"},
		{name: "delete_torrents", args: map[string]any{"filter": map[string]any{"worker_id": f.workerID}, "dry_run": true}, wantErr: "at least one criterion"},
	})
}

func TestBulkActionsByItems(t *testing.T) {
	f, state := newBulkFixture(t)
	broken := newFakeQBittorrent(t, map[string]http.HandlerFunc{
		"/api/v2/torrents/info": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "torrent list unavailable", http.StatusBadRequest)
		},
	})
	other, err := f.deps.Workers.CreateWorker(context.Background(), &schemas.WorkerCreateSchema{
		Name: "Broken", Type: "qbittorrent", URL: broken.URL, Username: "u", Password: "p",
	})
	require.NoError(t, err)

	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))
	call := func(name string, args map[string]any) string {
		result, text := callTool(t, session, name, args)
		require.False(t, result.IsError, text)
		return text
	}
	item := func(workerID, hash string) map[string]any { return map[string]any{"worker_id": workerID, "hash": hash} }
	items := []any{item(f.workerID, "AAA"), item(f.workerID, "aaa"), item(f.workerID, "zzz"), item(other.UUID.String(), "aaa"), item(f.workerID, "bbb")}

	statuses := func(reply bulkReply) []string {
		list := []string{}
		for _, outcome := range reply.Results {
			list = append(list, outcome.Hash+":"+outcome.Status)
		}
		return list
	}

	// requested order, a hash in other case is the same torrent
	reply := callBulk(t, call, "torrent_action", map[string]any{"action": "set_category", "category": " ", "items": items, "dry_run": true})
	assert.Nil(t, reply.Scope)
	assert.Equal(t, 2, reply.Matched)
	assert.Equal(t, []string{"aaa:would_apply", "zzz:not_found", "aaa:failed", "bbb:would_apply"}, statuses(reply))
	assert.Equal(t, `remove category "games"`, reply.Results[0].Effect)
	assert.Contains(t, reply.Results[2].Reason, "could not read the worker")
	assert.Contains(t, reply.Failed, other.UUID.String())
	assert.Equal(t, "games", state.get("aaa")["category"])

	reply = callBulk(t, call, "torrent_action", map[string]any{"action": "set_category", "category": "", "items": items})
	assert.Equal(t, 2, reply.Succeeded)
	assert.Equal(t, []string{"aaa:succeeded", "zzz:not_found", "aaa:failed", "bbb:succeeded"}, statuses(reply))
	assert.Equal(t, map[string]int{outcomeSucceeded: 2, outcomeNotFound: 1, outcomeFailed: 1}, reply.Counts)
	assert.Equal(t, "", state.get("aaa")["category"])
	assert.Equal(t, "", state.get("bbb")["category"])

	// a category is matched like the worker repository applies it
	reply = callBulk(t, call, "torrent_action", map[string]any{"action": "set_category", "category": " GAMES ", "items": []any{item(f.workerID, "ddd")}})
	assert.Equal(t, []string{"ddd:succeeded"}, statuses(reply))

	// nothing to send when no requested torrent exists
	reply = callBulk(t, call, "torrent_action", map[string]any{"action": "stop", "items": []any{item(f.workerID, "zzz")}})
	assert.Equal(t, []string{"zzz:not_found"}, statuses(reply))
	assert.Zero(t, f.qbt.called("/api/v2/torrents/stop"))

	reply = callBulk(t, call, "delete_torrents", map[string]any{"items": []any{item(f.workerID, "ccc")}, "dry_run": true})
	assert.Equal(t, outcomeWouldApply, reply.byHash["ccc"].Status)
	assert.Equal(t, "Charlie", reply.byHash["ccc"].Name)
	assert.NotNil(t, state.get("ccc"))
}

func TestSingleTorrentWritesReturnState(t *testing.T) {
	f, _ := newBulkFixture(t)
	session := connect(t, f.server, identity("admin", entities.APITokenScopeWrite))
	ref := func(extra map[string]any) map[string]any {
		args := map[string]any{"worker_id": f.workerID, "hash": "aaa"}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}
	runCalls(t, session, []toolCall{
		{name: "rename_torrent", args: ref(map[string]any{"new_name": "Alpha Renamed"}), check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "torrent renamed", out["message"])
			torrent := out["torrent"].(map[string]any)
			assert.Equal(t, "Alpha Renamed", torrent["name"])
			assert.Equal(t, "UPLOADING", torrent["state"])
			assert.Equal(t, "games", torrent["category"])
		}},
		{name: "set_torrent_tags", args: ref(map[string]any{"tags": []string{"one", "two"}}), check: func(t *testing.T, out map[string]any) {
			assert.Equal(t, "tags set", out["message"])
			assert.Equal(t, []any{"one", "two"}, out["tags"])
			torrent := out["torrent"].(map[string]any)
			assert.Equal(t, []any{"one", "two"}, torrent["tags"])
			assert.Equal(t, "Alpha Renamed", torrent["name"])
		}},
		{name: "torrent_action", args: map[string]any{"action": "stop", "items": []any{ref(nil)}}, check: func(t *testing.T, out map[string]any) {
			assert.EqualValues(t, 1, out["succeeded"])
			results := out["results"].([]any)
			require.Len(t, results, 1)
			result := results[0].(map[string]any)
			assert.Equal(t, outcomeSucceeded, result["status"])
			assert.Equal(t, "STOPPED_UPLOAD", result["torrent"].(map[string]any)["state"])
		}},
	})
}

func TestStopEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		log  string
		want string
	}{
		{"plain stop", `[{"id":1,"timestamp":1700000200000,"type":1,"message":"Torrent stopped. Torrent: \"Charlie\""}]`, stopPlainLogged},
		{"no entry", `[]`, stopNotLogged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := newStatefulTorrents()
			handlers := state.handlers()
			handlers["/api/v2/log/main"] = diagnosticReply(tc.log)
			f := newFixtureWithQBittorrent(t, newFakeQBittorrent(t, handlers))
			session := connect(t, f.server, identity("admin", entities.APITokenScopeRead))
			runCalls(t, session, []toolCall{
				{name: "get_torrent", args: map[string]any{"worker_id": f.workerID, "hash": "ccc"}, check: func(t *testing.T, out map[string]any) {
					assert.Equal(t, "unknown", out["stop_reason"])
					assert.Nil(t, out["stop_limit"])
					assert.Equal(t, tc.want, out["stop_evidence"])
				}},
			})
		})
	}
}

func TestBulkOutcomeRules(t *testing.T) {
	games := "games"
	task := func(state string) *entities.Task {
		return &entities.Task{Hash: "aaa", State: state, Category: "games", Tags: []string{"seed"}}
	}
	for _, tc := range []struct {
		action    string
		state     string
		wantAfter string // verifyOutcome status for a torrent in state
		unchanged bool   // alreadyApplied for a torrent in state
	}{
		{"stop", "STOPPED_UPLOAD", outcomeSucceeded, true},
		{"stop", "PAUSED_DOWNLOAD", outcomeSucceeded, true},
		{"stop", "UPLOADING", outcomeSent, false},
		{"start", "UPLOADING", outcomeSucceeded, true},
		{"start", "FORCED_UPLOAD", outcomeSucceeded, false},
		{"start", "STOPPED_DOWNLOAD", outcomeSent, false},
		{"force_resume", "FORCED_DOWNLOAD", outcomeSucceeded, true},
		{"force_resume", "UPLOADING", outcomeSent, false},
		{"force_recheck", "CHECKING_UPLOAD", outcomeSucceeded, false},
		{"force_recheck", "UPLOADING", outcomeSent, false},
		{"set_category", "UPLOADING", outcomeSucceeded, true},
		{"add_tags", "UPLOADING", outcomeSucceeded, true},
		{"queue_top", "QUEUED_DOWNLOAD", outcomeSent, false},
	} {
		t.Run(tc.action+" "+tc.state, func(t *testing.T) {
			schema := schemas.BulkTaskActionSchema{Action: tc.action, Category: &games, Tags: []string{"seed"}}
			status, _ := verifyOutcome(schema, task(tc.state))
			assert.Equal(t, tc.wantAfter, status)
			assert.Equal(t, tc.unchanged, alreadyApplied(schema, task(tc.state)) != "")
		})
	}

	t.Run("a torrent gone after a non-delete action failed", func(t *testing.T) {
		status, reason := verifyOutcome(schemas.BulkTaskActionSchema{Action: "stop"}, nil)
		assert.Equal(t, outcomeFailed, status)
		assert.Contains(t, reason, "no longer listed")
	})
	t.Run("a deleted torrent still listed was sent", func(t *testing.T) {
		status, _ := verifyOutcome(schemas.BulkTaskActionSchema{Action: "delete"}, task("UPLOADING"))
		assert.Equal(t, outcomeSent, status)
	})
	t.Run("tags missing after add_tags failed", func(t *testing.T) {
		status, reason := verifyOutcome(schemas.BulkTaskActionSchema{Action: "add_tags", Tags: []string{"seed", "new"}}, task("UPLOADING"))
		assert.Equal(t, outcomeFailed, status)
		assert.Equal(t, "missing tags after the change: new", reason)
	})
	t.Run("another category after set_category failed", func(t *testing.T) {
		other := "movies"
		status, _ := verifyOutcome(schemas.BulkTaskActionSchema{Action: "set_category", Category: &other}, task("UPLOADING"))
		assert.Equal(t, outcomeFailed, status)
	})
	t.Run("effects", func(t *testing.T) {
		assert.Equal(t, "add trackers: http://t/a", describeEffect(schemas.BulkTaskActionSchema{Action: "add_tracker", Trackers: []string{"http://t/a"}}, task("UPLOADING")))
		assert.Equal(t, "queue top", describeEffect(schemas.BulkTaskActionSchema{Action: "queue_top"}, task("UPLOADING")))
	})
	t.Run("requested tags keep the last value of a scope", func(t *testing.T) {
		assert.Equal(t, []string{"plain", "q::2"}, requestedTags([]string{" plain", "q::1", "", "plain", "q::2", "q::1"}))
	})
}
