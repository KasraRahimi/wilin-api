package router

import "database/sql"

// inTransaction saves everything that save does, or nothing if it returns an error.
func (r *Router) inTransaction(save func(tx *sql.Tx) error) error {
	tx, err := r.db.BeginTx(r.ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // does nothing after Commit
	if err := save(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// expectRow turns "no row was changed" into sql.ErrNoRows.
func expectRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected < 1 {
		return sql.ErrNoRows
	}
	return nil
}
