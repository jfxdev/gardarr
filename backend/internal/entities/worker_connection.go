package entities

import "time"

// WorkerConnection is the decrypted qBittorrent Web UI address and credentials
// of a worker. It never leaves the process: it exists for in-process clients
// that need Web API calls the shared qBittorrent client does not offer.
type WorkerConnection struct {
	URL            string
	Username       string
	Password       string
	RequestTimeout time.Duration
}
