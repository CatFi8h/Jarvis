package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jarvis-bot/internal/auth"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeErr writes {"error":{"code","message"}}.
func writeErr(w http.ResponseWriter, status int, code, msg string) {
	auth.WriteError(w, status, code, msg)
}

func badRequest(w http.ResponseWriter, format string, args ...any) {
	writeErr(w, http.StatusBadRequest, "validation_failed", fmt.Sprintf(format, args...))
}

func notFound(w http.ResponseWriter, what string) {
	writeErr(w, http.StatusNotFound, "not_found", what+" not found")
}

func internal(w http.ResponseWriter, r *http.Request, op string, err error) {
	logger().Error("api error", "op", op, "path", r.URL.Path, "err", err)
	writeErr(w, http.StatusInternalServerError, "internal", "internal error")
}

// decode reads a JSON body strictly (unknown fields are an error).
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body over 64 KB")
			return false
		}
		badRequest(w, "bad JSON body: %v", err)
		return false
	}
	return true
}

// page parses ?limit=&cursor= (cursor = the last id seen).
func page(w http.ResponseWriter, r *http.Request) (limit int, before *int64, ok bool) {
	limit = 50
	if s := r.URL.Query().Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 100 {
			badRequest(w, "limit must be 1–100")
			return 0, nil, false
		}
		limit = n
	}
	if c := r.URL.Query().Get("cursor"); c != "" {
		id, err := strconv.ParseInt(c, 10, 64)
		if err != nil || id <= 0 {
			badRequest(w, "bad cursor")
			return 0, nil, false
		}
		before = &id
	}
	return limit, before, true
}

// pageOut is {"items":[…],"next_cursor":…}. Callers fetch limit+1 rows; the
// extra one (if any) only tells us there is a next page.
type pageOut[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

func paginate[T any](items []T, limit int, id func(T) int64) pageOut[T] {
	out := pageOut[T]{Items: items}
	if out.Items == nil {
		out.Items = []T{}
	}
	if len(items) > limit {
		out.Items = items[:limit]
		c := itoa(id(items[limit-1]))
		out.NextCursor = &c
	}
	return out
}

// pathID parses the {id} path value.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		badRequest(w, "bad id")
		return 0, false
	}
	return id, true
}

// parseTime accepts RFC 3339 or YYYY-MM-DD (UTC midnight).
func parseTime(s string, def time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return def, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Parse("2006-01-02", s)
}

func principal(r *http.Request) auth.Principal {
	p, _ := auth.FromContext(r.Context())
	return p
}
