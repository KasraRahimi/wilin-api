// Package migrations holds the numbered SQL files that build the database.
//
// Never edit a file that has already run somewhere: goose won't notice.
// Add a new one instead. sqlc reads this folder too, so the tables are only described here.
package migrations

import (
	"database/sql"
	"embed"

	"github.com/pressly/goose/v3"
)

//go:embed *.sql
var files embed.FS

func setup() error {
	goose.SetBaseFS(files)
	return goose.SetDialect("mysql")
}

// Run applies the migrations this database hasn't had yet.
// goose lists the ones it has had in the goose_db_version table.
func Run(db *sql.DB) error {
	if err := setup(); err != nil {
		return err
	}
	return goose.Up(db, ".")
}

// RunTo stops after the given version. Tests use it to start from an older database.
func RunTo(db *sql.DB, version int64) error {
	if err := setup(); err != nil {
		return err
	}
	return goose.UpTo(db, ".", version)
}
