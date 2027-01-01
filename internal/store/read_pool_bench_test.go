package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// Mixed-load comparison of the pool layouts behind DB_READ_MAX_OPEN_CONNS. Each op is the
// database work of one API request against a random group of a seeded file-backed WAL DB:
//
//	60% open a group (group, members, balance snapshot transaction, expense list)
//	15% open an expense (itemized detail transaction)
//	 5% list the caller's groups
//	12% create an expense, 4% edit an expense, 4% record a payment for an expense
//
// Run (same op count for every layout, 2 clients per CPU):
//
//	go test -run '^$' -bench MixedLoadReaderPools -benchtime 20000x ./internal/store
//
// Besides ns/op it reports ops/s, read and write p50/p95/p99 in milliseconds, and lock
// errors. It fails on any lock error, unexpected error, or a group whose balances do not sum
// to zero after the run.

const (
	benchGroups          = 50
	benchMembersPerGroup = 6
	benchExpensesPerGrp  = 40
	benchClientsPerCPU   = 2
)

var benchLayouts = []struct {
	name string
	opts Options
}{
	{"single-pool", Options{SinglePool: true}},
	{"readers-1", Options{ReadMaxOpenConns: 1}},
	{"readers-4", Options{ReadMaxOpenConns: 4}},
	{"readers-8", Options{ReadMaxOpenConns: 8}},
}

func BenchmarkMixedLoadReaderPools(b *testing.B) {
	template := seedBenchTemplate(b)
	for _, layout := range benchLayouts {
		b.Run(layout.name, func(b *testing.B) {
			dbPath := filepath.Join(b.TempDir(), "split.db")
			copyFile(b, template, dbPath)
			s, err := OpenWithOptions(dbPath, layout.opts)
			if err != nil {
				b.Fatalf("open: %v", err)
			}
			defer s.Close()
			groups := loadBenchGroups(b, s)
			runMixedLoadBenchmark(b, s, groups)
		})
	}
}

func seedBenchTemplate(b *testing.B) string {
	b.Helper()
	dbPath := filepath.Join(b.TempDir(), "template.db")
	s, err := OpenWithOptions(dbPath, Options{SinglePool: true})
	if err != nil {
		b.Fatalf("open template: %v", err)
	}
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(42, 42))
	for g := 0; g < benchGroups; g++ {
		f := seedLedgerGroup(b, s, benchMembersPerGroup)
		for e := 0; e < benchExpensesPerGrp; e++ {
			var expenseID string
			if e%8 == 0 {
				detail, err := s.CreateItemizedExpense(ctx, f.itemizedInput(rng))
				if err != nil {
					b.Fatalf("seed itemized: %v", err)
				}
				expenseID = detail.Expense.ID
			} else {
				exp, err := s.CreateExpense(ctx, f.exactExpense(rng, []string{"USD", "EUR"}[e%2]))
				if err != nil {
					b.Fatalf("seed expense: %v", err)
				}
				expenseID = exp.ID
			}
			if e%5 == 0 {
				_, err := s.CreateSettlement(ctx, CreateSettlementInput{
					GroupID: f.groupID, ExpenseID: expenseID, FromMemberID: f.memberIDs[(e/5)%benchMembersPerGroup],
					PaymentMethod: domain.PaymentMethodCash, CreatedBy: f.userIDs[0],
				})
				if err != nil && !isExpectedRaceErr(err) && !errors.Is(err, ErrSettlementSelfPayment) &&
					!errors.Is(err, ErrSettlementFieldMismatch) {
					b.Fatalf("seed settlement: %v", err)
				}
			}
		}
	}
	if err := s.Close(); err != nil { // checkpoints the WAL into the main file
		b.Fatalf("close template: %v", err)
	}
	return dbPath
}

func copyFile(b *testing.B, src, dst string) {
	b.Helper()
	in, err := os.Open(src)
	if err != nil {
		b.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		b.Fatal(err)
	}
	if err := out.Close(); err != nil {
		b.Fatal(err)
	}
}

type benchGroup struct {
	*ledgerFixture
	expenseIDs []string
	itemized   map[string]bool
}

func loadBenchGroups(b *testing.B, s *Store) []*benchGroup {
	b.Helper()
	ctx := context.Background()
	rows, err := s.DB().QueryContext(ctx, `SELECT id FROM groups ORDER BY id`)
	if err != nil {
		b.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			b.Fatal(err)
		}
		ids = append(ids, id)
	}
	_ = rows.Close()

	groups := make([]*benchGroup, 0, len(ids))
	for _, gid := range ids {
		g := &benchGroup{ledgerFixture: &ledgerFixture{s: s, groupID: gid}, itemized: map[string]bool{}}
		members, err := s.ListGroupMembers(ctx, gid)
		if err != nil {
			b.Fatal(err)
		}
		for _, m := range members {
			g.memberIDs = append(g.memberIDs, m.ID)
			g.userIDs = append(g.userIDs, *m.UserID)
		}
		exps, err := s.ListExpenses(ctx, gid, ExpenseFilter{})
		if err != nil {
			b.Fatal(err)
		}
		for _, e := range exps {
			g.expenseIDs = append(g.expenseIDs, e.ID)
			g.itemized[e.ID] = e.SplitType == domain.SplitTypeItemized
		}
		groups = append(groups, g)
	}
	return groups
}

type latencies struct {
	mu         sync.Mutex
	reads      []time.Duration
	writes     []time.Duration
	settleOK   int
	settleMiss int
}

func (l *latencies) merge(w *benchWorker) {
	l.mu.Lock()
	l.reads = append(l.reads, w.reads...)
	l.writes = append(l.writes, w.writes...)
	l.settleOK += w.settleOK
	l.settleMiss += w.settleMiss
	l.mu.Unlock()
}

// benchRecentExpenses bounds each worker's ring of expenses it created.
const benchRecentExpenses = 64

// freshExpense is an expense a worker created, with who paid it.
type freshExpense struct {
	group *benchGroup
	id    string
	payer string
}

// benchWorker is one RunParallel goroutine's private state. Nothing in it is shared, so it
// needs no locking; it is merged into latencies once, when the goroutine finishes.
type benchWorker struct {
	rng        *rand.Rand
	reads      []time.Duration
	writes     []time.Duration
	recent     []freshExpense // ring of up to benchRecentExpenses entries
	next       int
	settleOK   int
	settleMiss int // settlements refused as already paid or over the limit
}

func (w *benchWorker) remember(e freshExpense) {
	if len(w.recent) < benchRecentExpenses {
		w.recent = append(w.recent, e)
		return
	}
	w.recent[w.next] = e
	w.next = (w.next + 1) % benchRecentExpenses
}

func percentileMS(sorted []time.Duration, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(float64(len(sorted)-1) * p)
	return float64(sorted[i].Microseconds()) / 1000
}

func runMixedLoadBenchmark(b *testing.B, s *Store, groups []*benchGroup) {
	ctx := context.Background()
	var (
		lat       latencies
		lockErrs  atomic.Int64
		otherErrs atomic.Int64
		firstErr  atomic.Value
		seed      atomic.Uint64
	)
	note := func(err error) {
		switch {
		case err == nil, isExpectedRaceErr(err), errors.Is(err, ErrSettlementSelfPayment),
			errors.Is(err, ErrSettlementFieldMismatch):
		case isLockErr(err):
			lockErrs.Add(1)
			firstErr.CompareAndSwap(nil, err.Error())
		default:
			otherErrs.Add(1)
			firstErr.CompareAndSwap(nil, err.Error())
		}
	}

	b.SetParallelism(benchClientsPerCPU)
	b.ResetTimer()
	start := time.Now()
	b.RunParallel(func(pb *testing.PB) {
		w := &benchWorker{rng: rand.New(rand.NewPCG(seed.Add(1), 7))}
		for pb.Next() {
			g := groups[w.rng.IntN(len(groups))]
			roll := w.rng.IntN(100)
			t0 := time.Now()
			var err error
			if roll < 80 {
				err = benchRead(ctx, s, g, w.rng, roll)
				w.reads = append(w.reads, time.Since(t0))
			} else {
				err = benchWrite(ctx, s, g, w, roll)
				w.writes = append(w.writes, time.Since(t0))
			}
			note(err)
		}
		lat.merge(w)
	})
	elapsed := time.Since(start)
	b.StopTimer()

	slices.Sort(lat.reads)
	slices.Sort(lat.writes)
	b.ReportMetric(float64(b.N)/elapsed.Seconds(), "ops/s")
	b.ReportMetric(percentileMS(lat.reads, 0.50), "read-p50-ms")
	b.ReportMetric(percentileMS(lat.reads, 0.95), "read-p95-ms")
	b.ReportMetric(percentileMS(lat.reads, 0.99), "read-p99-ms")
	b.ReportMetric(percentileMS(lat.writes, 0.50), "write-p50-ms")
	b.ReportMetric(percentileMS(lat.writes, 0.95), "write-p95-ms")
	b.ReportMetric(percentileMS(lat.writes, 0.99), "write-p99-ms")
	b.ReportMetric(float64(lockErrs.Load()), "lock-errors")
	b.ReportMetric(float64(lat.settleOK), "settlements")
	b.ReportMetric(float64(lat.settleMiss), "settle-refused")

	if n := lockErrs.Load() + otherErrs.Load(); n > 0 {
		b.Fatalf("%d lock errors, %d other errors; first: %v", lockErrs.Load(), otherErrs.Load(), firstErr.Load())
	}
	for _, g := range groups {
		balances, err := balanceSnapshot(ctx, s.ReadDB(), g.groupID)
		if err != nil {
			b.Fatalf("final snapshot: %v", err)
		}
		if err := checkConservation(balances); err != nil {
			b.Fatalf("group %s: %v", g.groupID, err)
		}
	}
}

func benchRead(ctx context.Context, s *Store, g *benchGroup, rng *rand.Rand, roll int) error {
	switch {
	case roll < 60: // open a group
		if _, err := s.GetGroup(ctx, g.groupID); err != nil {
			return err
		}
		if _, err := s.ListGroupMembers(ctx, g.groupID); err != nil {
			return err
		}
		balances, err := balanceSnapshot(ctx, s.ReadDB(), g.groupID)
		if err != nil {
			return err
		}
		if err := checkConservation(balances); err != nil {
			return fmt.Errorf("snapshot: %w", err)
		}
		_, err = s.ListExpenses(ctx, g.groupID, ExpenseFilter{})
		return err
	case roll < 75: // open an expense: itemized detail or plain expense, as the UI does
		id := g.expenseIDs[rng.IntN(len(g.expenseIDs))]
		if g.itemized[id] {
			_, err := s.GetItemizedExpenseDetail(ctx, id)
			return err
		}
		_, err := s.GetExpense(ctx, id, false)
		return err
	default: // list the caller's groups
		_, err := s.LoadUserGroups(ctx, g.userIDs[rng.IntN(len(g.userIDs))])
		return err
	}
}

func benchWrite(ctx context.Context, s *Store, g *benchGroup, w *benchWorker, roll int) error {
	rng := w.rng
	switch {
	case roll < 92:
		exp, err := s.CreateExpense(ctx, g.exactExpense(rng, "USD"))
		if err == nil {
			w.remember(freshExpense{group: g, id: exp.ID, payer: exp.PaidByMemberID})
		}
		return err
	case roll < 96:
		exp, err := s.GetExpense(ctx, g.expenseIDs[rng.IntN(len(g.expenseIDs))], false)
		if err != nil || exp.SplitType != domain.SplitTypeExact {
			return err
		}
		amount := int64(100 + rng.IntN(100_000))
		exp.PaidAmountMinor, exp.SettleAmountMinor = amount, amount
		exp.Splits = exactSplits(amount, g.memberIDs)
		_, err = s.UpdateExpense(ctx, exp)
		return err
	default:
		in := benchSettlementInput(g, w)
		_, err := s.CreateSettlement(ctx, in)
		switch {
		case err == nil:
			w.settleOK++
		case errors.Is(err, ErrAlreadySettled), errors.Is(err, ErrOverpayment):
			w.settleMiss++
		}
		return err
	}
}

// benchSettlementInput pays a member's remaining share of an expense the worker created, from a member other
// than its payer, so payments keep hitting the real write path in long runs. It falls back to
// the seeded expenses until the worker has created one.
func benchSettlementInput(g *benchGroup, w *benchWorker) CreateSettlementInput {
	rng := w.rng
	if len(w.recent) == 0 {
		return CreateSettlementInput{
			GroupID:       g.groupID,
			ExpenseID:     g.expenseIDs[rng.IntN(len(g.expenseIDs))],
			FromMemberID:  g.memberIDs[rng.IntN(len(g.memberIDs))],
			PaymentMethod: domain.PaymentMethodCash,
			CreatedBy:     g.userIDs[0],
		}
	}
	e := w.recent[rng.IntN(len(w.recent))]
	from := e.group.memberIDs[rng.IntN(len(e.group.memberIDs))]
	for from == e.payer {
		from = e.group.memberIDs[rng.IntN(len(e.group.memberIDs))]
	}
	return CreateSettlementInput{
		GroupID:       e.group.groupID,
		ExpenseID:     e.id,
		FromMemberID:  from,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     e.group.userIDs[0],
	}
}
