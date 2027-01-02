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

// WithIdempotency deduplicates retries on registered POST and batch claim routes.
func WithIdempotency(st *store.Store, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		batchClaims := r.Pattern == expenseClaimsPattern
		if r.Method != http.MethodPost && !batchClaims {
			next(w, r)
			return
		}

		key := strings.TrimSpace(r.Header.Get(IdempotencyKeyHeader))
		if key == "" {
			next(w, r)
			return
		}
		if !batchClaims && len(key) > maxIdempotencyKeyLength {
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

		// Serialize retries that share the same database key, even on different routes.
		lockKey := fmt.Sprintf("%p|%s|%s", st, p.User.ID, key)
		unlock := globalIdempotencyLocker.lock(lockKey)
		defer unlock()

		// Verify current membership before reading a cached response.
		pathVerified := false
		var batchViewerID string
		var batchCanAssignOthers bool
		if batchClaims {
			viewer, canAssignOthers, err := st.CanUserAccessExpense(r.Context(), r.PathValue("id"), p.User.ID)
			if err != nil {
				writeItemizedStoreError(w, err)
				return
			}
			if len(key) > maxIdempotencyKeyLength {
				WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Idempotency-Key header is too long", nil)
				return
			}
			batchViewerID, batchCanAssignOthers = viewer.ID, canAssignOthers
			pathVerified = true
		} else if strings.HasPrefix(r.URL.Path, "/api/v1/groups/") {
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

		replay := func(status int, body string) {
			if batchClaims && status == http.StatusOK {
				// A former full member can rejoin as a guest. Their old response
				// can contain other members' payout handles.
				var cached struct {
					ViewerID        string `json:"viewer_member_id"`
					CanAssignOthers bool   `json:"can_assign_others"`
				}
				if err := json.Unmarshal([]byte(body), &cached); err != nil ||
					cached.ViewerID != batchViewerID || (cached.CanAssignOthers && !batchCanAssignOthers) {
					WriteError(w, http.StatusForbidden, "FORBIDDEN", "Expense access changed since the original request", nil)
					return
				}
			}
			if !pathVerified && !verifyIdempotentReplayAccess(w, r.Context(), st, p, r.URL.Path, status, body) {
				return
			}
			writeIdempotentReplay(w, status, body)
		}

		var (
			storedMethod string
			storedPath   string
			storedCode   int
			storedBody   string
		)
		// Membership was verified above. This lookup is a plain read of committed rows, so it
		// uses the reader pool; the lookup after a unique conflict below stays on the writer.
		err := st.ReadDB().QueryRowContext(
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
			replay(storedCode, storedBody)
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

		// 401 and 403 are authorization refusals that wrote nothing. Leaving them unstored lets a
		// caller retry with the same key once its credentials or scopes are fixed.
		authRefused := statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden
		if statusCode < http.StatusInternalServerError && !authRefused {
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
					replay(c, b)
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
		ShareToken   string `json:"share_token"`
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
	// A share token lets people join the group, so replaying one needs manage:invites too.
	if envelope.ShareToken != "" && p.AuthMethod == AuthMethodBearer && !p.HasScope(auth.ScopeManageInvites) {
		WriteError(
			w,
			http.StatusForbidden,
			"INSUFFICIENT_SCOPE",
			"API token lacks required scope",
			map[string]any{"required_scope": auth.ScopeManageInvites},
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
