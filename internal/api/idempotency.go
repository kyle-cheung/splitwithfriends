package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

const (
	// IdempotencyKeyHeader is the HTTP header carrying a client-generated idempotency key.
	IdempotencyKeyHeader = "Idempotency-Key"

	// IdempotentReplayHeader is set to "true" when a cached idempotent response is replayed.
	IdempotentReplayHeader = "X-Idempotent-Replay"

	maxIdempotencyKeyLength = 256
	idempotencyPersistTTL   = 5 * time.Second
)

type idempotencyLockEntry struct {
	mu   sync.Mutex
	refs int
}

type idempotencyKeyLocker struct {
	mu      sync.Mutex
	entries map[string]*idempotencyLockEntry
}

var globalIdempotencyLocker = &idempotencyKeyLocker{
	entries: make(map[string]*idempotencyLockEntry),
}

func (l *idempotencyKeyLocker) lock(key string) func() {
	l.mu.Lock()
	entry, ok := l.entries[key]
	if !ok {
		entry = &idempotencyLockEntry{}
		l.entries[key] = entry
	}
	entry.refs++
	l.mu.Unlock()

	entry.mu.Lock()

	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.entries, key)
		}
		l.mu.Unlock()
	}
}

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

		// For receipt-first expense creation, enforce manage:groups BEFORE replaying any cached
		// response when the incoming request omits group_id (auto-creating a new group).
		if r.URL.Path == "/api/v1/receipts/create-expense" && p.AuthMethod == AuthMethodBearer && !p.HasScope(auth.ScopeManageGroups) {
			if r.Body != nil {
				rawBody, readErr := io.ReadAll(io.LimitReader(r.Body, MaxJSONBodyBytes+1))
				_ = r.Body.Close()
				r.Body = io.NopCloser(bytes.NewReader(rawBody))
				if readErr == nil && int64(len(rawBody)) <= MaxJSONBodyBytes {
					var peek struct {
						GroupID string `json:"group_id"`
					}
					if json.Unmarshal(rawBody, &peek) == nil && strings.TrimSpace(peek.GroupID) == "" {
						WriteError(
							w,
							http.StatusForbidden,
							"INSUFFICIENT_SCOPE",
							"API token lacks required scope",
							map[string]any{"required_scope": auth.ScopeManageGroups},
						)
						return
					}
				}
			}
		}

		// Ensure current full group membership BEFORE checking or replaying any cached
		// idempotent response so removed members can never replay prior group responses.
		pathVerified := false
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
				pathVerified = true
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
				pathVerified = true
			}
		}

		// Serialize concurrent retries sharing the same (store, user, method, path, key)
		// so only one request executes the mutation while siblings wait for its cached response.
		lockKey := fmt.Sprintf("%p|%s|%s|%s|%s", st, p.User.ID, r.Method, r.URL.Path, key)
		unlock := globalIdempotencyLocker.lock(lockKey)
		defer unlock()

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
			if !pathVerified && !verifyIdempotentReplayAccess(w, r.Context(), st, p, storedPath, storedCode, storedBody) {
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
			// Detach from request cancellation so a dropped client connection after DB commit
			// still persists the idempotency record for safe retries.
			persistCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), idempotencyPersistTTL)
			defer cancel()

			_, insertErr := st.DB().ExecContext(
				persistCtx,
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
					persistCtx,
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
					if !pathVerified && !verifyIdempotentReplayAccess(w, r.Context(), st, p, pth, c, b) {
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

// verifyIdempotentReplayAccess validates that the caller still has full group membership
// (and required Bearer scopes) for any group referenced in a cached idempotency response
// on routes whose URL path does not carry /groups/{id} or /expenses/{id}.
func verifyIdempotentReplayAccess(
	w http.ResponseWriter,
	ctx context.Context,
	st *store.Store,
	p *Principal,
	storedPath string,
	storedCode int,
	storedBody string,
) bool {
	if storedCode >= http.StatusBadRequest {
		return true
	}

	var envelope struct {
		ID           string `json:"id"`
		GroupID      string `json:"group_id"`
		CreatedGroup bool   `json:"created_group"`
		Group        *struct {
			ID string `json:"id"`
		} `json:"group"`
		Expense *struct {
			GroupID string `json:"group_id"`
		} `json:"expense"`
		Detail *struct {
			Expense *struct {
				GroupID string `json:"group_id"`
			} `json:"expense"`
		} `json:"detail"`
	}
	_ = json.Unmarshal([]byte(storedBody), &envelope)

	if envelope.CreatedGroup && p.AuthMethod == AuthMethodBearer && !p.HasScope(auth.ScopeManageGroups) {
		WriteError(
			w,
			http.StatusForbidden,
			"INSUFFICIENT_SCOPE",
			"API token lacks required scope",
			map[string]any{"required_scope": auth.ScopeManageGroups},
		)
		return false
	}

	var groupID string
	switch {
	case envelope.Group != nil && strings.TrimSpace(envelope.Group.ID) != "":
		groupID = strings.TrimSpace(envelope.Group.ID)
	case envelope.Detail != nil && envelope.Detail.Expense != nil && strings.TrimSpace(envelope.Detail.Expense.GroupID) != "":
		groupID = strings.TrimSpace(envelope.Detail.Expense.GroupID)
	case envelope.Expense != nil && strings.TrimSpace(envelope.Expense.GroupID) != "":
		groupID = strings.TrimSpace(envelope.Expense.GroupID)
	case strings.TrimSpace(envelope.GroupID) != "":
		groupID = strings.TrimSpace(envelope.GroupID)
	case storedPath == "/api/v1/groups" && strings.TrimSpace(envelope.ID) != "":
		groupID = strings.TrimSpace(envelope.ID)
	}

	if groupID == "" {
		if storedPath == "/api/v1/receipts/create-expense" {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
			return false
		}
		return true
	}

	if _, err := st.GetMemberByUserID(ctx, groupID, p.User.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
			return false
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify group membership", nil)
		return false
	}
	return true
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
