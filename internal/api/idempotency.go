package api

import (
	"bytes"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

const (
	// IdempotencyKeyHeader is the HTTP header carrying a client-generated idempotency key.
	IdempotencyKeyHeader = "Idempotency-Key"

	// IdempotentReplayHeader is set to "true" when a cached idempotent response is replayed.
	IdempotentReplayHeader = "X-Idempotent-Replay"

	maxIdempotencyKeyLength = 256
)

// WithIdempotency wraps a POST handler to deduplicate retries using the Idempotency-Key header.
// It activates only on POST requests with a non-empty Idempotency-Key and an authenticated Principal.
func WithIdempotency(st *store.Store, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next(w, r)
			return
		}

		key := strings.TrimSpace(r.Header.Get(IdempotencyKeyHeader))
		if key == "" {
			next(w, r)
			return
		}
		if len(key) > maxIdempotencyKeyLength {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Idempotency-Key header is too long", nil)
			return
		}

		p := PrincipalFromContext(r.Context())
		if p == nil || p.User == nil {
			next(w, r)
			return
		}

		// Ensure current group membership BEFORE checking or replaying any cached
		// idempotent response so removed members can never replay prior group responses.
		if strings.HasPrefix(r.URL.Path, "/api/v1/groups/") {
			if groupID := strings.TrimSpace(r.PathValue("id")); groupID != "" {
				if _, err := st.GetMemberByUserID(r.Context(), groupID, p.User.ID); err != nil {
					if errors.Is(err, store.ErrNotFound) {
						WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
						return
					}
					WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify group membership", nil)
					return
				}
			}
		} else if strings.HasPrefix(r.URL.Path, "/api/v1/expenses/") {
			if expenseID := strings.TrimSpace(r.PathValue("id")); expenseID != "" {
				exp, err := st.GetExpense(r.Context(), expenseID, false)
				if err != nil {
					if errors.Is(err, store.ErrExpenseNotFound) {
						WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
						return
					}
					WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify expense access", nil)
					return
				}
				if _, err := st.LookupMemberIDByUser(r.Context(), exp.GroupID, p.User.ID); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
						return
					}
					WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify group membership", nil)
					return
				}
			}
		}

		var (
			storedMethod string
			storedPath   string
			storedCode   int
			storedBody   string
		)
		err := st.DB().QueryRowContext(
			r.Context(),
			`SELECT method, path, response_code, response_body
			 FROM idempotency_keys
			 WHERE key = ? AND user_id = ?`,
			key,
			p.User.ID,
		).Scan(&storedMethod, &storedPath, &storedCode, &storedBody)
		if err == nil {
			if storedMethod != r.Method || storedPath != r.URL.Path {
				WriteError(
					w,
					http.StatusConflict,
					"IDEMPOTENCY_CONFLICT",
					"Idempotency key has already been used for a different endpoint",
					map[string]any{"idempotency_key": key},
				)
				return
			}
			writeIdempotentReplay(w, storedCode, storedBody)
			return
		}
		if !errors.Is(err, sql.ErrNoRows) {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to check idempotency key", nil)
			return
		}

		rec := newResponseRecorder()
		next(rec, r)

		statusCode := rec.statusCode
		bodyBytes := rec.body.Bytes()

		if statusCode < http.StatusInternalServerError {
			_, insertErr := st.DB().ExecContext(
				r.Context(),
				`INSERT INTO idempotency_keys (key, user_id, method, path, response_code, response_body)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				key,
				p.User.ID,
				r.Method,
				r.URL.Path,
				statusCode,
				string(bodyBytes),
			)
			if insertErr != nil && isSQLiteUniqueErr(insertErr) {
				// Another request with the same key committed concurrently; replay its stored response.
				var m, pth, b string
				var c int
				if lookupErr := st.DB().QueryRowContext(
					r.Context(),
					`SELECT method, path, response_code, response_body
					 FROM idempotency_keys
					 WHERE key = ? AND user_id = ?`,
					key,
					p.User.ID,
				).Scan(&m, &pth, &c, &b); lookupErr == nil {
					if m != r.Method || pth != r.URL.Path {
						WriteError(
							w,
							http.StatusConflict,
							"IDEMPOTENCY_CONFLICT",
							"Idempotency key has already been used for a different endpoint",
							map[string]any{"idempotency_key": key},
						)
						return
					}
					writeIdempotentReplay(w, c, b)
					return
				}
			}
		}

		copyHeaders(w.Header(), rec.header)
		w.WriteHeader(statusCode)
		if len(bodyBytes) > 0 {
			_, _ = w.Write(bodyBytes)
		}
	}
}

func writeIdempotentReplay(w http.ResponseWriter, statusCode int, body string) {
	if statusCode != http.StatusNoContent {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.Header().Set(IdempotentReplayHeader, "true")
	w.WriteHeader(statusCode)
	if len(body) > 0 {
		_, _ = w.Write([]byte(body))
	}
}

type responseRecorder struct {
	header      http.Header
	body        bytes.Buffer
	statusCode  int
	wroteHeader bool
}

func newResponseRecorder() *responseRecorder {
	return &responseRecorder{
		header:     make(http.Header),
		statusCode: http.StatusOK,
	}
}

func (r *responseRecorder) Header() http.Header {
	return r.header
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	r.statusCode = code
	r.wroteHeader = true
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.body.Write(b)
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func isSQLiteUniqueErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") ||
		strings.Contains(msg, "constraint failed: UNIQUE")
}
