package handler

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// jobListFilters builds only parameterized predicates and allowlisted sort clauses.
func jobListFilters(r *http.Request, table, dateColumn, scoreColumn string) (string, []any) {
	var where strings.Builder
	args := make([]any, 0, 5)
	if platform := r.URL.Query().Get("platform"); platform != "" {
		where.WriteString(" AND " + table + ".platform = ?")
		args = append(args, platform)
	}
	if search := strings.TrimSpace(r.URL.Query().Get("search")); search != "" {
		search = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(search))
		where.WriteString(" AND (LOWER(" + table + `.company) LIKE ? ESCAPE '\' OR LOWER(` + table + `.role) LIKE ? ESCAPE '\')`)
		args = append(args, "%"+search+"%", "%"+search+"%")
	}
	if score := r.URL.Query().Get("score"); score == "unknown" {
		where.WriteString(" AND " + scoreColumn + " IS NULL")
	} else if n, err := strconv.Atoi(score); err == nil && n >= 0 && n <= 10 {
		where.WriteString(" AND " + scoreColumn + " = ?")
		args = append(args, n)
	}
	if r.URL.Query().Get("today") == "true" {
		where.WriteString(" AND date(" + dateColumn + ") = date('now')")
	}
	return where.String(), args
}

func jobListOrder(r *http.Request, dateColumn, scoreColumn, idColumn string) string {
	switch r.URL.Query().Get("sort") {
	case "oldest":
		return " ORDER BY " + dateColumn + " ASC, " + idColumn + " ASC"
	case "score_desc":
		return " ORDER BY " + scoreColumn + " IS NULL, " + scoreColumn + " DESC, " + dateColumn + " DESC, " + idColumn + " DESC"
	case "score_asc":
		return " ORDER BY " + scoreColumn + " IS NULL, " + scoreColumn + " ASC, " + dateColumn + " DESC, " + idColumn + " DESC"
	default:
		return " ORDER BY " + dateColumn + " DESC, " + idColumn + " DESC"
	}
}

func (h *JobHandlers) writeJobListTotal(w http.ResponseWriter, r *http.Request, fromWhere string, args []any) bool {
	if r.URL.Query().Get("with_total") != "true" {
		return true
	}
	var total int
	if err := h.svc.DB.QueryRowContext(r.Context(), "SELECT COUNT(*) "+fromWhere, args...).Scan(&total); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "failed to count jobs"})
		return false
	}
	w.Header().Set("X-Total-Count", fmt.Sprint(total))
	return true
}
