//go:build cgo

package push

import (
	"errors"

	"github.com/mattn/go-sqlite3"
)

func isSQLiteUniqueViolation(err error) bool {
	var sqlite sqlite3.Error
	return errors.As(err, &sqlite) && sqlite.ExtendedCode == sqlite3.ErrConstraintUnique
}
