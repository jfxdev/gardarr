package worker

import "github.com/jfxdev/gardarr/internal/entities"

// GetWorkerConnection resolves the worker's Web UI address and credentials
func (r *Repository) GetWorkerConnection(worker *entities.Worker) (*entities.WorkerConnection, error) {
	urlValue, err := r.resolveWorkerURL(worker)
	if err != nil {
		return nil, err
	}
	username, err := r.resolveWorkerCredential(worker.QBittorrentUsername)
	if err != nil {
		return nil, err
	}
	password, err := r.resolveWorkerCredential(worker.QBittorrentPassword)
	if err != nil {
		return nil, err
	}
	return &entities.WorkerConnection{URL: urlValue, Username: username, Password: password, RequestTimeout: r.timeout}, nil
}
