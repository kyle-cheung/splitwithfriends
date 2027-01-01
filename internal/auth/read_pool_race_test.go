package auth

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func newFileTestService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.OpenWithOptions(filepath.Join(t.TempDir(), "split.db"), store.Options{ReadMaxOpenConns: 4})
	if err != nil {
		t.Fatalf("open file store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if !st.UsingSeparateReadPool() {
		t.Fatal("file store should use a separate read pool")
	}
	return NewService(st), st
}

// LookupAPIToken reads the token from the reader pool. If RevokeAPIToken commits after that
// read but before the last_used_at write, the lookup must fail instead of authenticating.
func TestLookupAPITokenRejectsTokenRevokedAfterRead(t *testing.T) {
	svc, st := newFileTestService(t)
	ctx := context.Background()
	user, err := svc.CreateUser(ctx, "Alice", "alice-race@example.com", "correct-horse-battery", "", "", "")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	plaintext, tok, err := svc.CreateAPIToken(ctx, user.ID, "CLI", []string{ScopeReadGroups})
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	// The revocation holds the writer, uncommitted.
	revokeTx, err := st.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin revoke: %v", err)
	}
	defer func() { _ = revokeTx.Rollback() }()
	if _, err := revokeTx.ExecContext(ctx,
		`UPDATE api_tokens SET revoked_at = ? WHERE id = ?`, formatTime(time.Now().UTC()), tok.ID); err != nil {
		t.Fatalf("revoke in tx: %v", err)
	}

	waitsBefore := st.DB().Stats().WaitCount
	type result struct{ err error }
	done := make(chan result, 1)
	go func() {
		_, _, err := svc.LookupAPIToken(ctx, plaintext)
		done <- result{err}
	}()

	// The lookup has read the still-active token and is now queued for the writer.
	deadline := time.Now().Add(5 * time.Second)
	for st.DB().Stats().WaitCount == waitsBefore {
		select {
		case r := <-done:
			t.Fatalf("lookup finished without waiting for the writer: %v", r.err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("lookup never queued for the writer")
		}
		time.Sleep(time.Millisecond)
	}
	if err := revokeTx.Commit(); err != nil {
		t.Fatalf("commit revoke: %v", err)
	}

	r := <-done
	if !errors.Is(r.err, ErrTokenRevoked) {
		t.Fatalf("lookup of a token revoked after the read: err = %v, want ErrTokenRevoked", r.err)
	}
	var lastUsed sql.NullString
	if err := st.DB().QueryRowContext(ctx, `SELECT last_used_at FROM api_tokens WHERE id = ?`, tok.ID).Scan(&lastUsed); err != nil {
		t.Fatalf("read last_used_at: %v", err)
	}
	if lastUsed.Valid {
		t.Fatalf("revoked token got last_used_at = %q", lastUsed.String)
	}
}

func TestLookupAPITokenOnReaderPool(t *testing.T) {
	svc, _ := newFileTestService(t)
	ctx := context.Background()
	user, err := svc.CreateUser(ctx, "Bob", "bob-pool@example.com", "correct-horse-battery", "", "", "")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	plaintext, tok, err := svc.CreateAPIToken(ctx, user.ID, "CLI", []string{ScopeReadGroups})
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	gotUser, gotTok, err := svc.LookupAPIToken(ctx, plaintext)
	if err != nil || gotUser.ID != user.ID || gotTok.LastUsedAt == nil {
		t.Fatalf("active token lookup = %+v, %+v, %v", gotUser, gotTok, err)
	}
	if err := svc.RevokeAPIToken(ctx, user.ID, tok.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, _, err := svc.LookupAPIToken(ctx, plaintext); !errors.Is(err, ErrTokenRevoked) {
		t.Fatalf("revoked token lookup: err = %v, want ErrTokenRevoked", err)
	}
}
