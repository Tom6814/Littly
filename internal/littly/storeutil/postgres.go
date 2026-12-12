// Package storeutil contains small SQL dialect adapters shared by v3 storage
// implementations. It does not own domain state or business rules.
package storeutil

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type PostgresDB struct{ *sql.DB }

func (db PostgresDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return db.DB.ExecContext(ctx, PostgresBind(query), args...)
}

func (db PostgresDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return db.DB.QueryContext(ctx, PostgresBind(query), args...)
}

func (db PostgresDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return db.DB.QueryRowContext(ctx, PostgresBind(query), args...)
}

type PostgresTx struct{ *sql.Tx }

func (tx PostgresTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return tx.Tx.ExecContext(ctx, PostgresBind(query), args...)
}

func (tx PostgresTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return tx.Tx.QueryContext(ctx, PostgresBind(query), args...)
}

func (tx PostgresTx) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return tx.Tx.QueryRowContext(ctx, PostgresBind(query), args...)
}

// PostgresBind translates positional ? placeholders to PostgreSQL $n. SQL in
// v3 stores never interpolates user data; this only rewrites parameter syntax.
func PostgresBind(query string) string {
	var out strings.Builder
	position := 1
	for _, r := range query {
		if r == '?' {
			fmt.Fprintf(&out, "$%d", position)
			position++
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}
