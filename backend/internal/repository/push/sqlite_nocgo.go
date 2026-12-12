//go:build !cgo

package push

// The SQLite driver needs cgo, so builds without it only run on Postgres.
func isSQLiteUniqueViolation(error) bool {
	return false
}
