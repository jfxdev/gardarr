package workermanager

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	workerrepository "github.com/jfxdev/gardarr/internal/repository/worker"
	"github.com/jfxdev/gardarr/internal/services/workerhealth"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// labelTestRepo serves one worker's tags, categories and tasks. Each list
// call pops the next response from its queue, so a test can make the
// listing after a write differ from the one before it.
type labelTestRepo struct {
	workerrepository.RepositoryInterface
	workers []*entities.Worker

	tagLists      [][]string
	tagErrs       []error
	categoryLists [][]entities.WorkerCategory
	taskLists     [][]*entities.Task
	taskErrs      []error

	deleteErr error
	removeErr error
	addErr    error
	added     []string
}

func pop[T any](queue *[]T) T {
	var zero T
	if len(*queue) == 0 {
		return zero
	}
	head := (*queue)[0]
	*queue = (*queue)[1:]
	return head
}

func (r *labelTestRepo) ListWorkers() ([]*entities.Worker, error) { return r.workers, nil }

func (r *labelTestRepo) GetWorkerByUUID(id uuid.UUID) (*entities.Worker, error) {
	return &entities.Worker{UUID: id}, nil
}

func (r *labelTestRepo) ListWorkerTags(*entities.Worker) ([]string, error) {
	return pop(&r.tagLists), pop(&r.tagErrs)
}

func (r *labelTestRepo) ListWorkerCategories(*entities.Worker) ([]entities.WorkerCategory, error) {
	return pop(&r.categoryLists), nil
}

func (r *labelTestRepo) ListWorkerTasks(*entities.Worker) ([]*entities.Task, error) {
	return pop(&r.taskLists), pop(&r.taskErrs)
}

func (r *labelTestRepo) DeleteWorkerTags(*entities.Worker, []string) error { return r.deleteErr }

func (r *labelTestRepo) RemoveWorkerCategories(*entities.Worker, []string) error { return r.removeErr }

func (r *labelTestRepo) AddWorkerTaskTags(_ *entities.Worker, hashes string, _ []string) error {
	r.added = append(r.added, hashes)
	return r.addErr
}

func newLabelService(repo *labelTestRepo) *Service {
	return &Service{repository: repo, health: workerhealth.NewService(noopProber{}, nil)}
}

func TestDeleteWorkerTagsFailures(t *testing.T) {
	id := uuid.NewString()

	t.Run("listing before fails", func(t *testing.T) {
		repo := &labelTestRepo{tagErrs: []error{errors.New("down")}}
		_, err := newLabelService(repo).DeleteWorkerTags(context.Background(), id, []string{"a"})
		require.ErrorContains(t, err, "failed to list tags: down")
	})

	t.Run("removal fails", func(t *testing.T) {
		repo := &labelTestRepo{tagLists: [][]string{{"a"}}, deleteErr: errors.New("boom")}
		_, err := newLabelService(repo).DeleteWorkerTags(context.Background(), id, []string{"a"})
		require.ErrorContains(t, err, "boom")
	})

	t.Run("verification fails", func(t *testing.T) {
		repo := &labelTestRepo{tagLists: [][]string{{"a"}}, tagErrs: []error{nil, errors.New("down")}}
		out, err := newLabelService(repo).DeleteWorkerTags(context.Background(), id, []string{"a"})
		require.NoError(t, err)
		assert.Empty(t, out.Deleted)
		assert.Contains(t, out.Failed["a"], "could not be verified: down")
	})

	t.Run("collateral is reported", func(t *testing.T) {
		repo := &labelTestRepo{tagLists: [][]string{{"Movies", "movies"}, {}}}
		out, err := newLabelService(repo).DeleteWorkerTags(context.Background(), id, []string{"Movies"})
		require.NoError(t, err)
		assert.Equal(t, []string{"Movies"}, out.Deleted)
		assert.Equal(t, []string{"movies"}, out.AlsoRemoved)
	})

	t.Run("nothing to remove", func(t *testing.T) {
		repo := &labelTestRepo{tagLists: [][]string{{"a"}}, deleteErr: errors.New("must not be called")}
		out, err := newLabelService(repo).DeleteWorkerTags(context.Background(), id, []string{"b"})
		require.NoError(t, err)
		assert.Equal(t, []string{"b"}, out.NotFound)
	})
}

func TestDeleteWorkerCategoriesFailures(t *testing.T) {
	id := uuid.NewString()
	repo := &labelTestRepo{
		categoryLists: [][]entities.WorkerCategory{{{Name: "a"}}},
		removeErr:     errors.New("boom"),
	}
	_, err := newLabelService(repo).DeleteWorkerCategories(context.Background(), id, []string{"a"})
	require.ErrorContains(t, err, "boom")
}

func TestExactLabelNames(t *testing.T) {
	names, err := exactLabelNames([]string{" a ", "A", " a "}, "tag", ",")
	require.NoError(t, err)
	assert.Equal(t, []string{" a ", "A"}, names, "names keep spaces and case, exact duplicates go")

	_, err = exactLabelNames([]string{"\t"}, "tag", ",")
	assert.ErrorIs(t, err, apierrors.ErrInvalidInput)
}

func TestDefaultTagsToApply(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tags    []string
		want    []string
		wantErr string
	}{
		{"trims and dedupes", []string{" a", "a", "", "b::1"}, []string{"a", "b::1"}, ""},
		{"comma", []string{"a,b"}, nil, "comma"},
		{"same scope twice", []string{"q::1", "q::2"}, nil, "exclusive scope"},
		{"empty", []string{" "}, nil, "no default tags"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := defaultTagsToApply(tc.tags)
			if tc.wantErr != "" {
				require.ErrorIs(t, err, apierrors.ErrInvalidInput)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestApplyCategoryDefaultTagsFailures(t *testing.T) {
	task := func(hash string, tags ...string) *entities.Task {
		return &entities.Task{Hash: hash, Name: hash, Category: "Movies", Tags: tags}
	}

	t.Run("worker listing fails", func(t *testing.T) {
		worker := &entities.Worker{UUID: uuid.New()}
		repo := &labelTestRepo{workers: []*entities.Worker{worker}, taskErrs: []error{errors.New("down")}}
		out, err := newLabelService(repo).ApplyCategoryDefaultTags(context.Background(), "movies", []string{"hd"}, "")
		require.NoError(t, err)
		require.Len(t, out.Workers, 1)
		assert.Equal(t, "failed to list tasks: down", out.Workers[0].Error)
	})

	t.Run("offline worker is skipped", func(t *testing.T) {
		worker := &entities.Worker{UUID: uuid.New()}
		repo := &labelTestRepo{workers: []*entities.Worker{worker}}
		service := newLabelService(repo)
		service.health.Seed(worker.UUID, nil, &workerrepository.WorkerError{Code: entities.WorkerErrorCodeConnectionRefused, Message: "connection refused"})
		out, err := service.ApplyCategoryDefaultTags(context.Background(), "movies", []string{"hd"}, "")
		require.NoError(t, err)
		assert.Equal(t, "connection refused", out.Workers[0].Error)
	})

	t.Run("add fails per torrent", func(t *testing.T) {
		repo := &labelTestRepo{taskLists: [][]*entities.Task{{task("a"), task("b", "hd")}}, addErr: errors.New("boom")}
		out, err := newLabelService(repo).ApplyCategoryDefaultTags(context.Background(), "movies", []string{"hd"}, uuid.NewString())
		require.NoError(t, err)
		result := out.Workers[0]
		assert.Equal(t, 2, result.Matched)
		assert.Equal(t, 1, result.Unchanged)
		assert.Equal(t, []entities.FailedTorrent{{Hash: "a", Name: "a", Error: "boom"}}, result.Failed)
		assert.Equal(t, []string{"a"}, repo.added)
	})

	t.Run("verification fails or torrent vanished", func(t *testing.T) {
		repo := &labelTestRepo{
			taskLists: [][]*entities.Task{{task("a"), task("b")}, {task("a", "hd")}},
		}
		out, err := newLabelService(repo).ApplyCategoryDefaultTags(context.Background(), "movies", []string{"hd"}, uuid.NewString())
		require.NoError(t, err)
		result := out.Workers[0]
		assert.Equal(t, []entities.TaggedTorrent{{Hash: "a", Name: "a", Added: []string{"hd"}}}, result.Updated)
		assert.Equal(t, []entities.FailedTorrent{{Hash: "b", Name: "b", Error: "torrent no longer listed on the worker"}}, result.Failed)

		repo = &labelTestRepo{
			taskLists: [][]*entities.Task{{task("a")}},
			taskErrs:  []error{nil, errors.New("down")},
		}
		out, err = newLabelService(repo).ApplyCategoryDefaultTags(context.Background(), "movies", []string{"hd"}, uuid.NewString())
		require.NoError(t, err)
		assert.Contains(t, out.Workers[0].Failed[0].Error, "could not be verified: down")
	})

	t.Run("invalid input", func(t *testing.T) {
		service := newLabelService(&labelTestRepo{})
		_, err := service.ApplyCategoryDefaultTags(context.Background(), " ", []string{"hd"}, "")
		assert.ErrorIs(t, err, apierrors.ErrInvalidInput)
		_, err = service.ApplyCategoryDefaultTags(context.Background(), "movies", []string{"hd"}, "nope")
		assert.ErrorIs(t, err, apierrors.ErrInvalidUUID)
	})
}
