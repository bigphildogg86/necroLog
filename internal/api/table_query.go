package api

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"unicode/utf8"
)

type tableQuery struct {
	filter string
	order  string
	limit  int64
	offset int64
}

// The searchable label follows the same account-first format as the UI.
func searchableSurvivor(account string) string {
	return "TRIM(" + account + ")||CASE WHEN COALESCE(TRIM(character),'') NOT IN ('',TRIM(" + account +
		")) THEN ' ('||TRIM(character)||')' ELSE '' END"
}

// Only server-owned column expressions may reach ORDER BY.
func readTableQuery(w http.ResponseWriter, r *http.Request, columns map[string][]string, fallback, tie string) (tableQuery, bool) {
	values := r.URL.Query()
	filter := strings.TrimSpace(values.Get("filter"))
	if utf8.RuneCountInString(filter) > 128 {
		writeError(w, http.StatusBadRequest, "filter must be 128 characters or fewer")
		return tableQuery{}, false
	}
	order := fallback
	if name := values.Get("sort"); name != "" {
		column, ok := columns[name]
		if !ok {
			writeError(w, http.StatusBadRequest, "unknown table sort column")
			return tableQuery{}, false
		}
		direction := " ASC NULLS LAST"
		switch values.Get("direction") {
		case "", "asc":
		case "desc":
			direction = " DESC NULLS LAST"
		default:
			writeError(w, http.StatusBadRequest, "sort direction must be asc or desc")
			return tableQuery{}, false
		}
		order = strings.Join(column, direction+", ") + direction + ", " + tie
	}
	limit, offset := page(r)
	return tableQuery{filter: filter, order: order, limit: limit, offset: offset}, true
}

// Count and page share a read snapshot, including when the offset has no rows.
func (q tableQuery) read(ctx context.Context, db *sql.DB, query, searchable, fields string, args []any, scan func(*sql.Rows) error) (int64, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	cte := query + ", matched AS (SELECT * FROM records WHERE :filter='' OR instr(lower(" + searchable + "),lower(:filter)) > 0)"
	args = append(args, sql.Named("filter", q.filter))
	var total int64
	if err := tx.QueryRowContext(ctx, cte+" SELECT COUNT(*) FROM matched", args...).Scan(&total); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, cte+" SELECT "+fields+" FROM matched ORDER BY "+q.order+" LIMIT :limit OFFSET :offset",
		append(args, sql.Named("limit", q.limit), sql.Named("offset", q.offset))...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return 0, err
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	return total, tx.Commit()
}
