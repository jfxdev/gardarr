package torrentmigration

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/pkg/torrentfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The end-to-end tests run against two real qBittorrent instances that share
// no storage, such as the ones in testdata/e2e/compose.yaml. They are skipped
// unless GARDARR_E2E_SOURCE_URL is set; see testdata/e2e/README.md.
type e2eEnv struct {
	sourceURL, destinationURL   string
	sourceData, destinationData string
	sourcePeer                  string
}

func loadE2EEnv(t *testing.T) e2eEnv {
	t.Helper()
	env := e2eEnv{
		sourceURL:       os.Getenv("GARDARR_E2E_SOURCE_URL"),
		destinationURL:  os.Getenv("GARDARR_E2E_DESTINATION_URL"),
		sourceData:      os.Getenv("GARDARR_E2E_SOURCE_DATA"),
		destinationData: os.Getenv("GARDARR_E2E_DESTINATION_DATA"),
		sourcePeer:      os.Getenv("GARDARR_E2E_SOURCE_PEER"),
	}
	if env.sourceURL == "" {
		t.Skip("GARDARR_E2E_SOURCE_URL is not set")
	}
	require.NotEmpty(t, env.destinationURL, "GARDARR_E2E_DESTINATION_URL")
	require.NotEmpty(t, env.sourceData, "GARDARR_E2E_SOURCE_DATA")
	require.NotEmpty(t, env.destinationData, "GARDARR_E2E_DESTINATION_DATA")
	require.NotEmpty(t, env.sourcePeer, "GARDARR_E2E_SOURCE_PEER")
	return env
}

// e2eWorkers maps the two fixed worker IDs to the real instances
type e2eWorkers struct{ env e2eEnv }

func (w e2eWorkers) GetWorkerConnection(_ context.Context, id string) (*entities.Worker, *entities.WorkerConnection, error) {
	workers, _ := w.ListWorkersBasic()
	for _, worker := range workers {
		if worker.UUID.String() == id {
			address := w.env.sourceURL
			if id == destinationID {
				address = w.env.destinationURL
			}
			return worker, &entities.WorkerConnection{URL: address, Username: "admin", Password: "unused", RequestTimeout: 30 * time.Second}, nil
		}
	}
	return nil, nil, os.ErrNotExist
}

func (w e2eWorkers) ListWorkersBasic() ([]*entities.Worker, error) {
	return []*entities.Worker{
		{UUID: uuid.MustParse(sourceID), Name: "e2e-source"},
		{UUID: uuid.MustParse(destinationID), Name: "e2e-destination"},
	}, nil
}

// e2eTorrent is content written to the source and seeded there
type e2eTorrent struct {
	name  string
	hash  string
	files map[string][]byte
}

// createSeededTorrent writes random files on the source, lets the source
// qBittorrent create a torrent of them and seed it, and configures it
func createSeededTorrent(t *testing.T, env e2eEnv, src *apiClient, private bool) e2eTorrent {
	t.Helper()
	ctx := context.Background()
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	torrent := e2eTorrent{name: "gardarr-e2e-" + hex.EncodeToString(suffix), files: map[string][]byte{
		"a.bin":     randomBytes(t, 3<<20),
		"sub/b.bin": randomBytes(t, 1<<20),
		"skip.txt":  randomBytes(t, 512<<10),
	}}
	for name, data := range torrent.files {
		file := filepath.Join(env.sourceData, torrent.name, name)
		writeShared(t, file, data)
	}

	resp, err := src.do(ctx, http.MethodPost, "/api/v2/torrentcreator/addTask", nil, formBody(url.Values{
		"sourcePath": {"/downloads/" + torrent.name}, "private": {strconv.FormatBool(private)},
		"startSeeding": {"true"}, "pieceSize": {strconv.Itoa(256 << 10)}, "format": {"v1"},
	}))
	require.NoError(t, err, "the source must be qBittorrent 5.0 or later to create torrents")
	var task struct {
		TaskID string `json:"taskID"`
	}
	defer resp.Body.Close()
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&task))

	var exported []byte
	require.Eventually(t, func() bool {
		var status []struct {
			Status string `json:"status"`
		}
		require.NoError(t, src.getJSON(ctx, "/api/v2/torrentcreator/status", url.Values{"taskID": {task.TaskID}}, &status))
		if len(status) == 0 || status[0].Status != "Finished" {
			return false
		}
		resp, err := src.do(ctx, http.MethodGet, "/api/v2/torrentcreator/torrentFile", url.Values{"taskID": {task.TaskID}}, nil)
		require.NoError(t, err)
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		exported = buf.Bytes()
		return true
	}, time.Minute, 200*time.Millisecond)
	torrent.hash, err = torrentfile.InfoHash(exported)
	require.NoError(t, err)

	// Wait for the source to seed it, then give it a configuration to preserve
	require.Eventually(t, func() bool {
		tt, err := src.torrent(ctx, torrent.hash)
		return err == nil && tt != nil && tt.AmountLeft == 0 && (tt.State == "uploading" || tt.State == "stalledUP")
	}, time.Minute, 200*time.Millisecond)
	files, err := src.files(ctx, torrent.hash)
	require.NoError(t, err)
	for _, f := range files {
		switch filepath.Base(f.Name) {
		case "skip.txt":
			require.NoError(t, src.setFilePriority(ctx, torrent.hash, []int{f.Index}, 0))
		case "b.bin":
			require.NoError(t, src.renameFile(ctx, torrent.hash, f.Name, filepath.Join(filepath.Dir(f.Name), "b-renamed.bin")))
		}
	}
	// File renames apply asynchronously
	require.Eventually(t, func() bool {
		files, err := src.files(ctx, torrent.hash)
		require.NoError(t, err)
		return slices.ContainsFunc(files, func(f qbtFile) bool { return filepath.Base(f.Name) == "b-renamed.bin" })
	}, 30*time.Second, 100*time.Millisecond)
	require.NoError(t, src.setCategory(ctx, torrent.hash, "e2e"))
	require.NoError(t, src.addTags(ctx, torrent.hash, []string{"e2e", "migrated"}))
	require.NoError(t, src.setShareLimits(ctx, torrent.hash, 3, 600, nil))
	require.NoError(t, src.rename(ctx, torrent.hash, "Gardarr E2E "+torrent.name))
	t.Cleanup(func() { _ = src.remove(context.Background(), torrent.hash, true) })
	return torrent
}

func formBody(form url.Values) func() (io.Reader, string, error) {
	return func() (io.Reader, string, error) {
		return bytes.NewBufferString(form.Encode()), "application/x-www-form-urlencoded", nil
	}
}

// writeShared writes a file the qBittorrent containers, which run as another
// user, must be able to read
func writeShared(t *testing.T, file string, data []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755)) // #nosec G301 -- read by the container's own user
	require.NoError(t, os.WriteFile(file, data, 0o644))        // #nosec G306 -- read by the container's own user
}

// readTestFile reads name within root, which cannot escape it
func readTestFile(t *testing.T, root, name string) []byte {
	t.Helper()
	data, err := fs.ReadFile(os.DirFS(root), name)
	require.NoError(t, err, name)
	return data
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	data := make([]byte, n)
	_, err := rand.Read(data)
	require.NoError(t, err)
	return data
}

func newE2EService(t *testing.T, env e2eEnv) *Service {
	t.Helper()
	svc := NewService(database.SetupTestDBWithForeignKeys(t), e2eWorkers{env: env})
	svc.pollInterval = 250 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		svc.Wait()
	})
	svc.Start(ctx)
	return svc
}

func e2eClients(t *testing.T, env e2eEnv) (*apiClient, *apiClient) {
	t.Helper()
	src, err := newAPIClient(&entities.WorkerConnection{URL: env.sourceURL, RequestTimeout: 30 * time.Second})
	require.NoError(t, err)
	dst, err := newAPIClient(&entities.WorkerConnection{URL: env.destinationURL, RequestTimeout: 30 * time.Second})
	require.NoError(t, err)
	return src, dst
}

func waitE2E(t *testing.T, svc *Service, id string, timeout time.Duration, statuses ...string) *Migration {
	t.Helper()
	var m *Migration
	require.Eventually(t, func() bool {
		var err error
		m, err = svc.Get(id)
		require.NoError(t, err)
		return slices.Contains(statuses, m.Status)
	}, timeout, 250*time.Millisecond, "migration never reached %v", statuses)
	return m
}

func TestE2EMigratePrivateTorrent(t *testing.T) {
	env := loadE2EEnv(t)
	src, dst := e2eClients(t, env)
	torrent := createSeededTorrent(t, env, src, true)
	t.Cleanup(func() { _ = dst.remove(context.Background(), torrent.hash, true) })
	svc := newE2EService(t, env)

	out, err := svc.Migrate(context.Background(), Request{
		SourceWorkerID: sourceID, DestinationWorkerID: destinationID, Hash: torrent.hash,
		DeleteSourceData: ptr(true), SourcePeers: []string{env.sourcePeer},
	})
	require.NoError(t, err)
	m := waitE2E(t, svc, out.(*Migration).ID, 3*time.Minute, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, m.Status, "%s: %s", m.ErrorCode, m.Error)
	t.Logf("migration: %+v", m)

	// The destination has the torrent, configured like the source was
	got, err := dst.torrent(context.Background(), torrent.hash)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "Gardarr E2E "+torrent.name, got.Name)
	assert.Equal(t, "e2e", got.Category)
	assert.ElementsMatch(t, []string{"e2e", "migrated"}, splitTags(got.Tags))
	assert.InDelta(t, 3, got.RatioLimit, 0.001)
	assert.Equal(t, int64(600), got.SeedingTimeLimit)
	assert.Zero(t, got.AmountLeft)
	files, err := dst.files(context.Background(), torrent.hash)
	require.NoError(t, err)
	names := map[string]int{}
	for _, f := range files {
		names[f.Name] = f.Priority
	}
	assert.Equal(t, 1, names[torrent.name+"/sub/b-renamed.bin"], "file renames are preserved")
	assert.Equal(t, 0, names[torrent.name+"/skip.txt"], "file selection is preserved")

	// The data on the destination disk is byte-identical
	for name, want := range map[string][]byte{"a.bin": torrent.files["a.bin"], "sub/b-renamed.bin": torrent.files["sub/b.bin"]} {
		data := readTestFile(t, env.destinationData, path.Join(torrent.name, name))
		assert.True(t, bytes.Equal(want, data), "%s differs on the destination", name)
	}

	// The source no longer has the torrent nor its files
	gone, err := src.torrent(context.Background(), torrent.hash)
	require.NoError(t, err)
	assert.Nil(t, gone)
	// qBittorrent deletes the files in the background after the removal
	assert.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(env.sourceData, torrent.name, "a.bin"))
		return os.IsNotExist(err)
	}, 30*time.Second, 100*time.Millisecond, "source files were deleted")
}

func TestE2EPartialDataAtDestinationIsLeftUntouched(t *testing.T) {
	env := loadE2EEnv(t)
	src, dst := e2eClients(t, env)
	torrent := createSeededTorrent(t, env, src, false)
	t.Cleanup(func() { _ = dst.remove(context.Background(), torrent.hash, false) })

	// Someone else's copy: the first half of a.bin matches, the rest does not
	foreign := slices.Clone(torrent.files["a.bin"])
	copy(foreign[len(foreign)/2:], randomBytes(t, len(foreign)/2))
	foreignPath := filepath.Join(env.destinationData, torrent.name, "a.bin")
	writeShared(t, foreignPath, foreign)
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(env.destinationData, torrent.name)) })

	svc := newE2EService(t, env)
	out, err := svc.Migrate(context.Background(), Request{
		SourceWorkerID: sourceID, DestinationWorkerID: destinationID, Hash: torrent.hash,
		DeleteSourceData: ptr(true), SourcePeers: []string{env.sourcePeer},
	})
	require.NoError(t, err)
	m := waitE2E(t, svc, out.(*Migration).ID, 2*time.Minute, StatusCompleted, StatusFailed)
	require.Equal(t, StatusFailed, m.Status)
	assert.Equal(t, CodeDestinationHasData, m.ErrorCode, m.Error)
	t.Logf("migration: %+v", m)

	data := readTestFile(t, env.destinationData, path.Join(torrent.name, "a.bin"))
	assert.True(t, bytes.Equal(foreign, data), "the foreign file was not modified")
	left, err := dst.torrent(context.Background(), torrent.hash)
	require.NoError(t, err)
	assert.Nil(t, left, "the torrent the migration added was removed again")
	still, err := src.torrent(context.Background(), torrent.hash)
	require.NoError(t, err)
	require.NotNil(t, still, "the source is untouched")
	assert.Zero(t, still.AmountLeft)
}

func TestE2EStallThenCancelKeepsSource(t *testing.T) {
	env := loadE2EEnv(t)
	src, dst := e2eClients(t, env)
	torrent := createSeededTorrent(t, env, src, true)
	t.Cleanup(func() { _ = dst.remove(context.Background(), torrent.hash, true) })
	svc := newE2EService(t, env)
	svc.stallUnit = 3 * time.Second

	// Without source_peers the destination cannot find the source: no tracker,
	// DHT, LSD or PeX in the test swarm
	out, err := svc.Migrate(context.Background(), Request{
		SourceWorkerID: sourceID, DestinationWorkerID: destinationID, Hash: torrent.hash,
		DeleteSourceData: ptr(true), StallTimeoutMinutes: 1,
	})
	require.NoError(t, err)
	id := out.(*Migration).ID
	m := waitE2E(t, svc, id, 2*time.Minute, StatusCompleted, StatusFailed)
	require.Equal(t, StatusFailed, m.Status)
	assert.Equal(t, CodeStalled, m.ErrorCode, m.Error)
	t.Logf("migration: %+v", m)

	_, err = svc.Cancel(context.Background(), id, true)
	require.NoError(t, err)
	m = waitE2E(t, svc, id, time.Minute, StatusCanceled, StatusFailed)
	require.Equal(t, StatusCanceled, m.Status, m.Error)
	left, err := dst.torrent(context.Background(), torrent.hash)
	require.NoError(t, err)
	assert.Nil(t, left)
	still, err := src.torrent(context.Background(), torrent.hash)
	require.NoError(t, err)
	require.NotNil(t, still)
	assert.Zero(t, still.AmountLeft)
	_, err = os.Stat(filepath.Join(env.sourceData, torrent.name, "a.bin"))
	assert.NoError(t, err, "source files are kept")
}
