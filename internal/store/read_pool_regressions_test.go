package store

import (
	"context"
	"database/sql"
	"errors"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

// The API handler checks access on the reader pool, then calls SetItemClaims on the writer. A
// ReleaseSeat that commits in between must not let the stale seat claim.
func TestSetItemClaimsRechecksViewerAfterReleaseSeat(t *testing.T) {
	s, _ := openFileStore(t, Options{ReadMaxOpenConns: 4})
	f := seedLedgerGroup(t, s, 3)
	ctx := context.Background()
	detail, err := s.CreateItemizedExpense(ctx, f.itemizedInput(rand.New(rand.NewPCG(1, 1))))
	if err != nil {
		t.Fatalf("create itemized: %v", err)
	}
	expenseID, itemID := detail.Expense.ID, detail.Items[0].ID

	// What the handler read before the release committed.
	staleViewer, isFull, err := s.CanUserAccessExpense(ctx, expenseID, f.userIDs[1])
	if err != nil || !isFull {
		t.Fatalf("access check: full=%v err=%v", isFull, err)
	}
	if err := s.ReleaseSeat(ctx, f.groupID, f.memberIDs[1]); err != nil {
		t.Fatalf("release seat: %v", err)
	}

	for name, in := range map[string]SetItemClaimsInput{
		"own toggle": {MemberID: staleViewer.ID, On: boolPtr(true)},
		"assign all": {All: true},
	} {
		if _, err := s.SetItemClaims(ctx, expenseID, itemID, staleViewer, in); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s with released seat: err = %v, want ErrForbidden", name, err)
		}
	}
	after, err := s.GetItemizedExpenseDetail(ctx, expenseID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if n := len(after.Items[0].Claims); n != 0 {
		t.Fatalf("released seat still wrote %d claims", n)
	}
	if _, err := s.SetItemClaims(ctx, expenseID, itemID, nil, SetItemClaimsInput{All: true}); !errors.Is(err, ErrForbidden) {
		t.Errorf("nil viewer: err = %v, want ErrForbidden", err)
	}

	// A seat that still holds is accepted.
	owner, _, err := s.CanUserAccessExpense(ctx, expenseID, f.userIDs[0])
	if err != nil {
		t.Fatalf("owner access: %v", err)
	}
	if _, err := s.SetItemClaims(ctx, expenseID, itemID, owner, SetItemClaimsInput{All: true}); err != nil {
		t.Fatalf("owner claim: %v", err)
	}
}

// A share-link guest may only toggle their own claim, even when calling the store directly,
// and loses that once their seat is released.
func TestSetItemClaimsLimitsGuestsInTheWriteTransaction(t *testing.T) {
	s, _ := openFileStore(t, Options{ReadMaxOpenConns: 2})
	f := seedLedgerGroup(t, s, 2)
	ctx := context.Background()
	detail, err := s.CreateItemizedExpense(ctx, f.itemizedInput(rand.New(rand.NewPCG(2, 2))))
	if err != nil {
		t.Fatalf("create itemized: %v", err)
	}
	expenseID, itemID := detail.Expense.ID, detail.Items[0].ID
	token, err := s.GetOrCreateExpenseShareToken(ctx, expenseID, false)
	if err != nil {
		t.Fatalf("share token: %v", err)
	}
	guestUserID := NewID("usr")
	if _, err := s.DB().ExecContext(ctx,
		`INSERT INTO users (id, name, email, password_hash) VALUES (?, 'Guest', 'guest-regress@example.com', 'h')`,
		guestUserID); err != nil {
		t.Fatalf("insert guest: %v", err)
	}
	if _, _, _, err := s.GrantExpenseShareAccess(ctx, token, guestUserID, "", "Guest"); err != nil {
		t.Fatalf("guest join: %v", err)
	}
	guest, isFull, err := s.CanUserAccessExpense(ctx, expenseID, guestUserID)
	if err != nil || isFull {
		t.Fatalf("guest access: full=%v err=%v", isFull, err)
	}

	for name, in := range map[string]SetItemClaimsInput{
		"assign all":       {All: true},
		"replace set":      {MemberIDs: []string{guest.ID}},
		"toggle someone":   {MemberID: f.memberIDs[0], On: boolPtr(true)},
		"toggle no member": {On: boolPtr(true)},
	} {
		if _, err := s.SetItemClaims(ctx, expenseID, itemID, guest, in); !errors.Is(err, ErrForbidden) {
			t.Errorf("guest %s: err = %v, want ErrForbidden", name, err)
		}
	}
	if _, err := s.SetItemClaims(ctx, expenseID, itemID, guest, SetItemClaimsInput{MemberID: guest.ID, On: boolPtr(true)}); err != nil {
		t.Fatalf("guest own toggle: %v", err)
	}

	if err := s.ReleaseSeat(ctx, f.groupID, guest.ID); err != nil {
		t.Fatalf("release guest: %v", err)
	}
	if _, err := s.SetItemClaims(ctx, expenseID, itemID, guest, SetItemClaimsInput{MemberID: guest.ID, On: boolPtr(false)}); !errors.Is(err, ErrForbidden) {
		t.Errorf("released guest toggle: err = %v, want ErrForbidden", err)
	}
}

func TestReadDSNOverridesConflictingCallerParams(t *testing.T) {
	cases := []struct{ in, want string }{
		{
			in: "file:/tmp/split.db?_query_only=0&_pragma=journal_mode(DELETE)&_pragma=Query_Only(0)&cache=shared",
			// The writer keeps caller query_only settings; only journal mode is Open's.
			want: "file:/tmp/split.db?_query_only=0&_pragma=Query_Only(0)&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)",
		},
		{
			in:   "/tmp/split.db?_journal_mode=DELETE&_journal=MEMORY&_auto_vacuum=1&_pragma=busy_timeout(9000)",
			want: "/tmp/split.db?_auto_vacuum=1&_pragma=busy_timeout(9000)&_pragma=foreign_keys(1)&_pragma=synchronous(1)",
		},
	}
	for _, tc := range cases {
		if got := buildSQLiteDSN(tc.in); got != tc.want {
			t.Errorf("buildSQLiteDSN(%q)\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}

	readCases := []struct{ in, want string }{
		{
			in:   "file:/tmp/split.db?_query_only=0&_pragma=journal_mode(DELETE)&_pragma=Query_Only(0)&cache=shared",
			want: "file:/tmp/split.db?cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)&_query_only=1",
		},
		{
			in:   "/tmp/split.db?_auto_vacuum=1&_vacuum=2&_pragma=writable_schema(1)&_pragma=auto_vacuum(1)",
			want: "/tmp/split.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)&_query_only=1",
		},
		{
			in:   "/tmp/split.db?_query_only=false",
			want: "/tmp/split.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)&_query_only=1",
		},
	}
	for _, tc := range readCases {
		if got := buildSQLiteReadDSN(tc.in); got != tc.want {
			t.Errorf("buildSQLiteReadDSN(%q)\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}

// Caller DSN parameters that would leave readers writable or flip the file out of WAL are
// overridden on the first connections and on every reconnect.
func TestConflictingCallerDSNStillYieldsReadOnlyWALReaders(t *testing.T) {
	const readers = 2
	dsn := "file:" + filepath.Join(t.TempDir(), "split.db") +
		"?_query_only=0&_pragma=journal_mode(DELETE)&_pragma=query_only(0)&_journal_mode=DELETE"
	s, err := OpenWithOptions(dsn, Options{ReadMaxOpenConns: readers})
	if err != nil {
		t.Fatalf("open with conflicting DSN: %v", err)
	}
	defer s.Close()
	assertAllReaderConnsPragmas(t, s, readers)

	// Drop every idle reader and writer connection so the next use reconnects.
	closedBefore := s.ReadDB().Stats().MaxIdleClosed
	s.ReadDB().SetMaxIdleConns(0)
	s.ReadDB().SetMaxIdleConns(readers)
	if s.ReadDB().Stats().MaxIdleClosed <= closedBefore {
		t.Fatal("reader connections were not closed, so no reconnect is being tested")
	}
	writerClosedBefore := s.DB().Stats().MaxIdleClosed
	s.DB().SetMaxIdleConns(0)
	s.DB().SetMaxIdleConns(1)
	if s.DB().Stats().MaxIdleClosed <= writerClosedBefore {
		t.Fatal("writer connection was not closed, so no reconnect is being tested")
	}

	ctx := context.Background()
	var mode string
	if err := s.DB().QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("reconnected writer journal_mode = %q (err %v), want wal", mode, err)
	}
	f := seedLedgerGroup(t, s, 2) // writes still work on the writer
	assertAllReaderConnsPragmas(t, s, readers)
	if _, err := s.ReadDB().ExecContext(ctx, `DELETE FROM groups`); err == nil {
		t.Fatal("reconnected reader accepted a write")
	}
	if _, err := s.GetGroup(ctx, f.groupID); err != nil {
		t.Fatalf("read on reconnected reader: %v", err)
	}
}

func TestSQLiteFilePathMatchesSQLiteURIRules(t *testing.T) {
	cases := map[string]string{
		"/data/split.db":                         "/data/split.db",
		"./data/split.db?_pragma=foo(1)":         "./data/split.db",
		"file:/data/split.db?mode=rwc":           "/data/split.db",
		"file:/data/my%20dir/split.db":           "/data/my dir/split.db",
		"file:///data/split.db":                  "/data/split.db",
		"file://localhost/data/a%25b/split.db":   "/data/a%b/split.db",
		"file:data/split.db":                     "data/split.db",
		"file:/data/bad%zzescape/split.db?x=1":   "/data/bad%zzescape/split.db",
		"file://example.com/data/split.db?x=1":   "//example.com/data/split.db",
		"file:/data/a+b/split.db":                "/data/a+b/split.db",
		"file:/data/split.db?cache=shared&x=%20": "/data/split.db",
	}
	for in, want := range cases {
		if got := sqliteFilePath(in); got != want {
			t.Errorf("sqliteFilePath(%q) = %q, want %q", in, got, want)
		}
	}

	// Open creates the decoded directory, which is where SQLite puts the file.
	dir := t.TempDir()
	s, err := Open("file:" + filepath.Join(dir, "my%20dir", "split.db"))
	if err != nil {
		t.Fatalf("open percent-encoded URI: %v", err)
	}
	defer s.Close()
	if _, err := os.Stat(filepath.Join(dir, "my dir", "split.db")); err != nil {
		t.Fatalf("database not at decoded path: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "my%20dir")); !os.IsNotExist(err) {
		t.Fatalf("created the literal percent-encoded directory (stat err %v)", err)
	}
}

func TestPingOnNilUnopenedAndClosedStore(t *testing.T) {
	ctx := context.Background()
	var nilStore *Store
	if err := nilStore.Ping(ctx); !errors.Is(err, ErrStoreClosed) {
		t.Errorf("nil store Ping = %v, want ErrStoreClosed", err)
	}
	if err := (&Store{}).Ping(ctx); !errors.Is(err, ErrStoreClosed) {
		t.Errorf("unopened store Ping = %v, want ErrStoreClosed", err)
	}
	for name, opts := range map[string]Options{"reader pool": {ReadMaxOpenConns: 2}, "single pool": {SinglePool: true}} {
		s, _ := openFileStore(t, opts)
		if err := s.Ping(ctx); err != nil {
			t.Fatalf("%s: open store Ping = %v", name, err)
		}
		if err := s.Close(); err != nil {
			t.Fatalf("%s: Close = %v", name, err)
		}
		if err := s.Ping(ctx); !errors.Is(err, ErrStoreClosed) {
			t.Errorf("%s: closed store Ping = %v, want ErrStoreClosed", name, err)
		}
	}
}

// Concurrent Close calls must all wait for one ordered shutdown (readers, then writer).
func TestConcurrentCloseIsSerialized(t *testing.T) {
	for i := 0; i < 5; i++ {
		s, dbPath := openFileStore(t, Options{ReadMaxOpenConns: 4})
		seedLedgerGroup(t, s, 2)
		assertAllReaderConnsPragmas(t, s, 4) // leave four idle readers open

		const callers = 16
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make(chan error, callers)
		for c := 0; c < callers; c++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs <- s.Close()
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent Close: %v", err)
			}
		}
		if err := s.ReadDB().PingContext(context.Background()); err == nil {
			t.Fatal("reader pool open after Close")
		}
		if err := s.DB().PingContext(context.Background()); err == nil {
			t.Fatal("writer pool open after Close")
		}
		if _, err := os.Stat(dbPath + "-wal"); !os.IsNotExist(err) {
			t.Fatalf("WAL left behind after concurrent Close (stat err %v)", err)
		}
	}
}

// Reader DSNs keep only allowlisted parameters, so a write pragma in DB_PATH (even a
// schema-qualified one) never runs on a reader connection, including after reconnects.
func TestReaderDSNAllowlistBlocksWritePragmasOnReconnect(t *testing.T) {
	const readers = 2
	dir := t.TempDir()
	dsn := "file:" + filepath.Join(dir, "split.db") +
		"?cache=private&_pragma=user_version(7)&_pragma=main.journal_mode(DELETE)&_pragma=cache_size(-4000)"
	s, err := OpenWithOptions(dsn, Options{ReadMaxOpenConns: readers})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	ctx := context.Background()

	// The writer is the caller's to configure; reset user_version on its live connection
	// so any later change can only come from a reader.
	if _, err := s.DB().ExecContext(ctx, `PRAGMA user_version = 3`); err != nil {
		t.Fatalf("reset user_version: %v", err)
	}
	for round := 0; round < 2; round++ {
		closedBefore := s.ReadDB().Stats().MaxIdleClosed
		s.ReadDB().SetMaxIdleConns(0)
		s.ReadDB().SetMaxIdleConns(readers)
		if round > 0 && s.ReadDB().Stats().MaxIdleClosed <= closedBefore {
			t.Fatal("reader connections were not closed, so no reconnect is being tested")
		}
		assertAllReaderConnsPragmas(t, s, readers)
	}
	var version int
	var mode string
	if err := s.DB().QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 3 {
		t.Fatalf("user_version = %d (err %v), want 3: a reader ran a write pragma", version, err)
	}
	if err := s.DB().QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q (err %v), want wal", mode, err)
	}

	// The allowed, connection-local pragma still reaches readers.
	conn, err := s.ReadDB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var cacheSize int
	err = conn.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&cacheSize)
	_ = conn.Close()
	if err != nil || cacheSize != -4000 {
		t.Fatalf("reader cache_size = %d (err %v), want -4000", cacheSize, err)
	}

	// A reconnected writer drops the schema-qualified journal_mode too.
	s.DB().SetMaxIdleConns(0)
	s.DB().SetMaxIdleConns(1)
	if err := s.DB().QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("reconnected writer journal_mode = %q (err %v), want wal", mode, err)
	}
}

func TestReadDSNAllowlist(t *testing.T) {
	in := "file:/tmp/split.db?cache=shared&vfs=unix&mode=rwc&immutable=1&nolock=1&_txlock=immediate" +
		"&_time_format=sqlite&_timezone=UTC&_pragma=temp_store(2)&_pragma=mmap_size(0)" +
		"&_pragma=user_version(7)&_pragma=main.cache_size(10)&_pragma=Journal_Mode(DELETE)&_query_only=0"
	want := "file:/tmp/split.db?cache=shared&vfs=unix&mode=rwc&_time_format=sqlite&_timezone=UTC" +
		"&_pragma=temp_store(2)&_pragma=mmap_size(0)" +
		"&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)&_query_only=1"
	if got := buildSQLiteReadDSN(in); got != want {
		t.Errorf("buildSQLiteReadDSN\n got %q\nwant %q", got, want)
	}
	if got, want := buildSQLiteDSN("/tmp/split.db?_pragma=main.journal_mode(DELETE)&_pragma=user_version(7)"),
		"/tmp/split.db?_pragma=user_version(7)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)"; got != want {
		t.Errorf("writer DSN\n got %q\nwant %q", got, want)
	}
}

// Ping notices a writer closed on its own, without waiting on a busy writer.
func TestPingDetectsClosedWriterWithoutWaitingOnIt(t *testing.T) {
	ctx := context.Background()

	busy, _ := openFileStore(t, Options{ReadMaxOpenConns: 2})
	tx, err := busy.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `PRAGMA user_version = 9`); err != nil {
		t.Fatal(err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if err := busy.Ping(pingCtx); err != nil {
		t.Fatalf("Ping with an open write transaction = %v, want nil", err)
	}

	for name, opts := range map[string]Options{"reader pool": {ReadMaxOpenConns: 2}, "single pool": {SinglePool: true}} {
		s, _ := openFileStore(t, opts)
		if err := s.DB().Close(); err != nil {
			t.Fatalf("%s: close writer: %v", name, err)
		}
		if err := s.Ping(ctx); err == nil {
			t.Errorf("%s: Ping after the writer was closed = nil, want an error", name)
		}
	}
}

// A literal '?' in a file name needs a file: URI with %3F; a bare '?' starts the query.
func TestFileURIWithEncodedQuestionMark(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenWithOptions("file:"+filepath.Join(dir, "a%3Fb.db"), Options{ReadMaxOpenConns: 2})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	if _, err := os.Stat(filepath.Join(dir, "a?b.db")); err != nil {
		t.Fatalf("database not at a?b.db: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a%3Fb.db")); !os.IsNotExist(err) {
		t.Fatalf("created literal a%%3Fb.db (stat err %v)", err)
	}
	f := seedLedgerGroup(t, s, 2)
	if _, err := s.GetGroup(context.Background(), f.groupID); err != nil {
		t.Fatalf("read through reader pool: %v", err)
	}
}

// The driver runs a _pragma value verbatim after "pragma ", so a reader accepts only a single
// simple pragma: an allowlisted name and one bare value, nothing else.
func TestReaderPragmaValuesMustBeSingleSimplePragmas(t *testing.T) {
	required := "&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)&_query_only=1"
	cases := []struct{ in, want string }{
		{"/tmp/s.db?_pragma=busy_timeout(5000);PRAGMA user_version=7", "/tmp/s.db?" + required[1:]},
		{"/tmp/s.db?_pragma=busy_timeout(1)%3BPRAGMA%20user_version%3D7", "/tmp/s.db?" + required[1:]},
		{"/tmp/s.db?_pragma=cache_size(-4000)--x", "/tmp/s.db?" + required[1:]},
		{"/tmp/s.db?_pragma=cache_size(1)/*x*/", "/tmp/s.db?" + required[1:]},
		{"/tmp/s.db?_pragma=temp_store('memory')", "/tmp/s.db?" + required[1:]},
		{"/tmp/s.db?_pragma=temp_store(2) 3", "/tmp/s.db?" + required[1:]},
		{"/tmp/s.db?_pragma=busy_timeout", "/tmp/s.db?" + required[1:]},
		// Accepted forms keep the caller's value, and the default for that pragma is not added.
		{"/tmp/s.db?_pragma=cache_size(-4000)", "/tmp/s.db?_pragma=cache_size(-4000)" + required},
		{"/tmp/s.db?_pragma=temp_store=MEMORY", "/tmp/s.db?_pragma=temp_store=MEMORY" + required},
		{"/tmp/s.db?_pragma=synchronous(NORMAL)",
			"/tmp/s.db?_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_query_only=1"},
		{"/tmp/s.db?_pragma=busy_timeout( 9000 )",
			"/tmp/s.db?_pragma=busy_timeout( 9000 )&_pragma=foreign_keys(1)&_pragma=synchronous(1)&_query_only=1"},
	}
	for _, tc := range cases {
		if got := buildSQLiteReadDSN(tc.in); got != tc.want {
			t.Errorf("buildSQLiteReadDSN(%q)\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}

	// End to end: the injected statement never runs on a reader connection.
	dir := t.TempDir()
	s, err := OpenWithOptions("file:"+filepath.Join(dir, "split.db")+"?_pragma=cache_size(-2000)%3BPRAGMA%20user_version%3D7",
		Options{ReadMaxOpenConns: 2})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	if _, err := s.DB().ExecContext(ctx, `PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	s.ReadDB().SetMaxIdleConns(0)
	s.ReadDB().SetMaxIdleConns(2)
	assertAllReaderConnsPragmas(t, s, 2)
	var version int
	if err := s.DB().QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 3 {
		t.Fatalf("user_version = %d (err %v), want 3: a reader ran injected SQL", version, err)
	}
}

// SQLite accepts quoted identifiers and extra statements, so the writer's journal_mode filter
// looks through quoting and across statements.
func TestWriterDSNDropsQuotedAndSmuggledJournalMode(t *testing.T) {
	required := "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)"
	for _, v := range []string{
		`"journal_mode"(DELETE)`,
		"`journal_mode`(DELETE)",
		`[journal_mode](DELETE)`,
		`"main"."journal_mode"(DELETE)`,
		`main.'journal_mode'=DELETE`,
		`JOURNAL_MODE = delete`,
		`cache_size(1);PRAGMA journal_mode=DELETE`,
	} {
		in := "/tmp/s.db?_pragma=" + url.QueryEscape(v)
		if got, want := buildSQLiteDSN(in), "/tmp/s.db?"+required; got != want {
			t.Errorf("buildSQLiteDSN(_pragma=%s)\n got %q\nwant %q", v, got, want)
		}
	}
	// Other writer pragmas are the caller's and stay.
	if got, want := buildSQLiteDSN("/tmp/s.db?_pragma=cache_size(-4000)"), "/tmp/s.db?_pragma=cache_size(-4000)&"+required; got != want {
		t.Errorf("writer cache_size\n got %q\nwant %q", got, want)
	}

	// End to end: a reconnected writer stays in WAL.
	dir := t.TempDir()
	s, err := OpenWithOptions("file:"+filepath.Join(dir, "split.db")+"?_pragma="+url.QueryEscape(`"main"."journal_mode"(DELETE)`),
		Options{ReadMaxOpenConns: 2})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	s.DB().SetMaxIdleConns(0)
	s.DB().SetMaxIdleConns(1)
	var mode string
	if err := s.DB().QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("reconnected writer journal_mode = %q (err %v), want wal", mode, err)
	}
}

// SQLite applies the last mode= URI parameter, and ignores a #fragment.
func TestIsMemoryDBUsesLastModeParameter(t *testing.T) {
	cases := map[string]bool{
		":memory:":                                 true,
		"file::memory:?cache=shared":               true,
		"file:/tmp/x.db?mode=memory":               true,
		"file:/tmp/x.db?mode=rwc&mode=memory":      true,
		"file:/tmp/x.db?mode=memory&mode=rwc":      false,
		"file:/tmp/x.db?mode=MEMORY":               true,
		"file:/tmp/x.db?mode=memory#frag":          true,
		"file:/tmp/x.db?mode=rwc#mode=memory":      false,
		"file:/tmp/x.db":                           false,
		"/tmp/x.db":                                false,
		"file:/tmp/x.db?cache=shared&mode=rwc&x=1": false,
	}
	for in, want := range cases {
		if got := isMemoryDB(in); got != want {
			t.Errorf("isMemoryDB(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSQLiteFilePathLocalhostCaseAndFragment(t *testing.T) {
	cases := map[string]string{
		"file://LOCALHOST/data/split.db":       "/data/split.db",
		"file://LocalHost/data/split.db?x=1":   "/data/split.db",
		"file:/data/split.db#frag":             "/data/split.db",
		"file:/data/split.db?mode=rwc#frag":    "/data/split.db",
		"file:/data/split.db#frag?mode=rwc":    "/data/split.db",
		"file:/data/a%23b.db#frag":             "/data/a#b.db",
		"/data/a#b.db":                         "/data/a#b.db", // plain paths have no fragments
		"file://example.com/data/split.db#x=1": "//example.com/data/split.db",
	}
	for in, want := range cases {
		if got := sqliteFilePath(in); got != want {
			t.Errorf("sqliteFilePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// The driver applies _busy_timeout/_timeout, _foreign_keys/_fk and _synchronous/_sync itself,
// and _busy_timeout before any _pragma, so a shorthand counts as setting that pragma.
func TestDriverShorthandCountsAsRequiredPragma(t *testing.T) {
	cases := []struct{ in, writer, reader string }{
		{
			in:     "/tmp/s.db?_busy_timeout=9000",
			writer: "/tmp/s.db?_busy_timeout=9000&_pragma=foreign_keys(1)&_pragma=synchronous(1)",
			reader: "/tmp/s.db?_busy_timeout=9000&_pragma=foreign_keys(1)&_pragma=synchronous(1)&_query_only=1",
		},
		{
			in:     "/tmp/s.db?_timeout=7000&_fk=1&_sync=NORMAL",
			writer: "/tmp/s.db?_timeout=7000&_fk=1&_sync=NORMAL",
			reader: "/tmp/s.db?_timeout=7000&_fk=1&_sync=NORMAL&_query_only=1",
		},
		{
			in:     "/tmp/s.db?_foreign_keys=1&_synchronous=1",
			writer: "/tmp/s.db?_foreign_keys=1&_synchronous=1&_pragma=busy_timeout(5000)",
			reader: "/tmp/s.db?_foreign_keys=1&_synchronous=1&_pragma=busy_timeout(5000)&_query_only=1",
		},
		{
			// An empty shorthand is ignored by the driver, so the default still applies.
			in:     "/tmp/s.db?_busy_timeout=",
			writer: "/tmp/s.db?_busy_timeout=&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)",
			reader: "/tmp/s.db?_busy_timeout=&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)&_query_only=1",
		},
	}
	for _, tc := range cases {
		if got := buildSQLiteDSN(tc.in); got != tc.writer {
			t.Errorf("buildSQLiteDSN(%q)\n got %q\nwant %q", tc.in, got, tc.writer)
		}
		if got := buildSQLiteReadDSN(tc.in); got != tc.reader {
			t.Errorf("buildSQLiteReadDSN(%q)\n got %q\nwant %q", tc.in, got, tc.reader)
		}
	}

	// End to end: the caller's timeout reaches the writer and every reader, including after
	// reconnects.
	const readers = 2
	s, err := OpenWithOptions(filepath.Join(t.TempDir(), "split.db")+"?_busy_timeout=9000", Options{ReadMaxOpenConns: readers})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	var timeout int
	if err := s.DB().QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&timeout); err != nil || timeout != 9000 {
		t.Fatalf("writer busy_timeout = %d (err %v), want 9000", timeout, err)
	}
	for round := 0; round < 2; round++ {
		s.ReadDB().SetMaxIdleConns(0)
		s.ReadDB().SetMaxIdleConns(readers)
		conns := make([]*sql.Conn, 0, readers)
		for i := 0; i < readers; i++ {
			c, err := s.ReadDB().Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			conns = append(conns, c)
		}
		for i, c := range conns {
			p, err := readConnPragmas(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			want := connPragmas{journalMode: "wal", foreignKeys: 1, busyTimeout: 9000, synchronous: 1, queryOnly: 1}
			if p != want {
				t.Errorf("round %d reader %d pragmas = %+v, want %+v", round, i, p, want)
			}
			_ = c.Close()
		}
	}
}

// snapshotBalances computes the group's ledger from one snapshot, as the snapshot handler does.
func snapshotBalances(snap *GroupSnapshot) map[string]split.CurrencyBalanceSummary {
	return split.ComputeGroupBalances(snap.Members, snap.Expenses, snap.Settlements)
}

// LoadGroupSnapshot reads from the reader pool: it completes while a write transaction holds
// the writer, sees only committed data, and every snapshot under concurrent writes conserves
// money.
func TestGroupSnapshotUsesReaderPool(t *testing.T) {
	s, _ := openFileStore(t, Options{ReadMaxOpenConns: 4})
	f := seedLedgerGroup(t, s, 4)
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(11, 12))
	exp, err := s.CreateExpense(ctx, f.exactExpense(rng, "USD"))
	if err != nil {
		t.Fatalf("create expense: %v", err)
	}

	tx, err := s.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin write tx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE expenses SET title = 'Pending' WHERE id = ?`, exp.ID); err != nil {
		t.Fatalf("write in tx: %v", err)
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	snap, err := s.LoadGroupSnapshot(readCtx, f.groupID, f.userIDs[1])
	cancel()
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("snapshot while the writer is busy: %v", err)
	}
	if len(snap.Expenses) != 1 || snap.Expenses[0].Title != "Dinner" {
		_ = tx.Rollback()
		t.Fatalf("snapshot saw uncommitted data: %+v", snap.Expenses)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if snap, err = s.LoadGroupSnapshot(ctx, f.groupID, f.userIDs[1]); err != nil || snap.Expenses[0].Title != "Pending" {
		t.Fatalf("snapshot after commit = %+v, %v", snap, err)
	}

	// Concurrent writers and snapshot readers: no lock errors, conserved ledgers.
	var (
		wg       sync.WaitGroup
		stop     = make(chan struct{})
		mu       sync.Mutex
		failures []string
		snaps    int
		ids      = []string{exp.ID}
	)
	fail := func(msg string) {
		mu.Lock()
		if len(failures) < 10 {
			failures = append(failures, msg)
		}
		mu.Unlock()
	}
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wrng := rand.New(rand.NewPCG(uint64(w), 13))
			for i := 0; i < 40; i++ {
				var err error
				switch i % 3 {
				case 0, 1:
					var e *domain.Expense
					e, err = s.CreateExpense(ctx, f.exactExpense(wrng, []string{"USD", "EUR"}[i%2]))
					if err == nil {
						mu.Lock()
						ids = append(ids, e.ID)
						mu.Unlock()
					}
				case 2:
					mu.Lock()
					id := ids[wrng.IntN(len(ids))]
					mu.Unlock()
					_, err = s.CreateSettlement(ctx, CreateSettlementInput{
						GroupID: f.groupID, ExpenseID: id, FromMemberID: f.memberIDs[wrng.IntN(len(f.memberIDs))],
						PaymentMethod: "cash", CreatedBy: f.userIDs[0],
					})
				}
				if err != nil && (isLockErr(err) || !(isExpectedRaceErr(err) ||
					errors.Is(err, ErrSettlementSelfPayment) || errors.Is(err, ErrSettlementFieldMismatch))) {
					fail("writer: " + err.Error())
				}
			}
		}()
	}
	var readers sync.WaitGroup
	for r := 0; r < 4; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				snap, err := s.LoadGroupSnapshot(ctx, f.groupID, f.userIDs[r%len(f.userIDs)])
				if err != nil {
					fail("snapshot: " + err.Error())
					continue
				}
				if err := checkConservation(snapshotBalances(snap)); err != nil {
					fail("snapshot ledger: " + err.Error())
				}
				mu.Lock()
				snaps++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	close(stop)
	readers.Wait()
	for _, msg := range failures {
		t.Error(msg)
	}
	if snaps == 0 {
		t.Fatal("no snapshots ran")
	}
}

// appendRequiredPragmas must pick shorthand values exactly as modernc.org/sqlite's dsnPick
// does: case-sensitive keys, the first value of a key, and an alias that overrides the primary
// key even when empty. Only a non-empty pick runs, so only that counts as the caller's setting.
func TestRequiredPragmasFollowDriverShorthandPick(t *testing.T) {
	const fk, bt, sy = "_pragma=foreign_keys(1)", "_pragma=busy_timeout(5000)", "_pragma=synchronous(1)"
	cases := []struct{ in, want string }{
		// Empty alias overrides a populated primary: the driver runs nothing, so add the default.
		{"/tmp/s.db?_foreign_keys=on&_fk=", "/tmp/s.db?_foreign_keys=on&_fk=&" + fk + "&" + bt + "&" + sy},
		{"/tmp/s.db?_busy_timeout=9000&_timeout=", "/tmp/s.db?_busy_timeout=9000&_timeout=&" + fk + "&" + bt + "&" + sy},
		{"/tmp/s.db?_synchronous=1&_sync=", "/tmp/s.db?_synchronous=1&_sync=&" + fk + "&" + bt + "&" + sy},
		// Populated alias wins over an empty primary.
		{"/tmp/s.db?_foreign_keys=&_fk=1", "/tmp/s.db?_foreign_keys=&_fk=1&" + bt + "&" + sy},
		// First value of a duplicated key.
		{"/tmp/s.db?_busy_timeout=9000&_busy_timeout=", "/tmp/s.db?_busy_timeout=9000&_busy_timeout=&" + fk + "&" + sy},
		{"/tmp/s.db?_busy_timeout=&_busy_timeout=9000", "/tmp/s.db?_busy_timeout=&_busy_timeout=9000&" + fk + "&" + bt + "&" + sy},
		// Keys are case-sensitive: the driver ignores _FK and _Busy_Timeout.
		{"/tmp/s.db?_FK=1&_Busy_Timeout=9000", "/tmp/s.db?_FK=1&_Busy_Timeout=9000&" + fk + "&" + bt + "&" + sy},
	}
	for _, tc := range cases {
		if got := buildSQLiteDSN(tc.in); got != tc.want {
			t.Errorf("buildSQLiteDSN(%q)\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}

	// End to end on an already-migrated database: foreign keys stay on for the writer and for
	// reconnected readers.
	dir := t.TempDir()
	path := filepath.Join(dir, "split.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	const readers = 2
	s, err := OpenWithOptions(path+"?_foreign_keys=on&_fk=", Options{ReadMaxOpenConns: readers})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	s.DB().SetMaxIdleConns(0)
	s.DB().SetMaxIdleConns(1)
	var on int
	if err := s.DB().QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&on); err != nil || on != 1 {
		t.Fatalf("reconnected writer foreign_keys = %d (err %v), want 1", on, err)
	}
	if _, err := s.DB().ExecContext(ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES ('mem_x', 'grp_missing', NULL, 'X', 'member')`,
	); err == nil {
		t.Fatal("orphan insert succeeded: foreign keys are off on the writer")
	}
	for round := 0; round < 2; round++ {
		s.ReadDB().SetMaxIdleConns(0)
		s.ReadDB().SetMaxIdleConns(readers)
		assertAllReaderConnsPragmas(t, s, readers)
	}
}
