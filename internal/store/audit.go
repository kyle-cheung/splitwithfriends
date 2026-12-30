package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

type auditActorContextKey struct{}

// WithAuditActor attaches actor to ctx so transactional store mutations record
// who performed the action and via which auth method.
func WithAuditActor(ctx context.Context, actor domain.AuditActor) context.Context {
	return context.WithValue(ctx, auditActorContextKey{}, actor)
}

// AuditActorFromContext returns the AuditActor attached to ctx, if any.
func AuditActorFromContext(ctx context.Context) (domain.AuditActor, bool) {
	if ctx == nil {
		return domain.AuditActor{}, false
	}
	actor, ok := ctx.Value(auditActorContextKey{}).(domain.AuditActor)
	return actor, ok
}

// ExpenseHistoryPage holds a consistent snapshot page of expense audit events.
type ExpenseHistoryPage struct {
	Events        []domain.ExpenseAuditEvent
	Total         int
	HasMore       bool
	NextBeforeSeq *int64
}

func auditActorForMutation(ctx context.Context, fallbackUserID string) domain.AuditActor {
	actor, ok := AuditActorFromContext(ctx)
	if !ok {
		return domain.AuditActor{UserID: strings.TrimSpace(fallbackUserID)}
	}
	if strings.TrimSpace(actor.UserID) == "" && strings.TrimSpace(fallbackUserID) != "" {
		actor.UserID = strings.TrimSpace(fallbackUserID)
	}
	return actor
}

func resolveAuditActorTx(ctx context.Context, tx *sql.Tx, groupID string, actor domain.AuditActor) domain.AuditActor {
	resolved := domain.AuditActor{
		UserID:     strings.TrimSpace(actor.UserID),
		MemberID:   strings.TrimSpace(actor.MemberID),
		Name:       strings.TrimSpace(actor.Name),
		AuthMethod: strings.TrimSpace(actor.AuthMethod),
	}
	if resolved.AuthMethod == "" {
		resolved.AuthMethod = "session"
	}

	if resolved.MemberID == "" && resolved.UserID != "" {
		var memberID, displayName string
		err := tx.QueryRowContext(
			ctx,
			`SELECT id, display_name FROM group_members WHERE group_id = ? AND user_id = ?`,
			groupID,
			resolved.UserID,
		).Scan(&memberID, &displayName)
		if err == nil {
			resolved.MemberID = strings.TrimSpace(memberID)
			if resolved.Name == "" {
				resolved.Name = strings.TrimSpace(displayName)
			}
		}
	}

	if resolved.Name == "" && resolved.MemberID != "" {
		var displayName string
		err := tx.QueryRowContext(
			ctx,
			`SELECT display_name FROM group_members WHERE id = ? AND group_id = ?`,
			resolved.MemberID,
			groupID,
		).Scan(&displayName)
		if err == nil {
			resolved.Name = strings.TrimSpace(displayName)
		}
	}

	if resolved.Name == "" && resolved.UserID != "" {
		var userName string
		err := tx.QueryRowContext(
			ctx,
			`SELECT name FROM users WHERE id = ?`,
			resolved.UserID,
		).Scan(&userName)
		if err == nil {
			resolved.Name = strings.TrimSpace(userName)
		}
	}

	return resolved
}

func loadMemberNameMapTx(ctx context.Context, exec queryExecutor, groupID string) (map[string]string, error) {
	rows, err := exec.QueryContext(
		ctx,
		`SELECT id, display_name FROM group_members WHERE group_id = ?`,
		groupID,
	)
	if err != nil {
		return nil, fmt.Errorf("load member names for audit: %w", err)
	}
	defer rows.Close()

	names := make(map[string]string)
	for rows.Next() {
		var id, displayName string
		if err := rows.Scan(&id, &displayName); err != nil {
			return nil, fmt.Errorf("scan member name for audit: %w", err)
		}
		names[id] = displayName
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate member names for audit: %w", err)
	}
	return names, nil
}

// computeAuditEventHash computes an unambiguous SHA-256 chain hash over all immutable
// fields of an expense audit event. Nullable FK columns (actor_user_id, actor_member_id)
// are intentionally excluded so ON DELETE SET NULL on member/user removal preserves chain validity.
func computeAuditEventHash(
	prevHash, id, groupID, expenseID, actorNameSnapshot, authMethod, action, changesJSON, createdAt string,
) string {
	canonical, _ := json.Marshal([]string{
		prevHash,
		id,
		groupID,
		expenseID,
		actorNameSnapshot,
		authMethod,
		action,
		changesJSON,
		createdAt,
	})
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

func insertAuditEventTx(
	ctx context.Context,
	tx *sql.Tx,
	groupID, expenseID string,
	actor domain.AuditActor,
	action string,
	changes any,
	now time.Time,
) error {
	resolved := resolveAuditActorTx(ctx, tx, groupID, actor)

	changesJSON := "{}"
	if changes != nil {
		raw, err := json.Marshal(changes)
		if err != nil {
			return fmt.Errorf("marshal audit changes for %s: %w", action, err)
		}
		trimmed := strings.TrimSpace(string(raw))
		if trimmed != "" && trimmed != "null" {
			changesJSON = trimmed
		}
	}

	var prevHash string
	err := tx.QueryRowContext(
		ctx,
		`SELECT event_hash FROM expense_audit_events WHERE expense_id = ? ORDER BY seq DESC LIMIT 1`,
		expenseID,
	).Scan(&prevHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("lookup previous audit hash: %w", err)
	}

	var actorUserID any
	if resolved.UserID != "" {
		actorUserID = resolved.UserID
	}
	var actorMemberID any
	if resolved.MemberID != "" {
		actorMemberID = resolved.MemberID
	}
	if now.IsZero() {
		now = time.Now().UTC().Truncate(time.Second)
	}

	eventID := NewID("evt")
	createdAtStr := formatStoreTime(now)
	eventHash := computeAuditEventHash(
		prevHash,
		eventID,
		groupID,
		expenseID,
		resolved.Name,
		resolved.AuthMethod,
		action,
		changesJSON,
		createdAtStr,
	)

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO expense_audit_events (
			id, group_id, expense_id, actor_user_id, actor_member_id,
			actor_name_snapshot, auth_method, action, changes_json,
			prev_hash, event_hash, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		eventID,
		groupID,
		expenseID,
		actorUserID,
		actorMemberID,
		resolved.Name,
		resolved.AuthMethod,
		action,
		changesJSON,
		prevHash,
		eventHash,
		createdAtStr,
	); err != nil {
		return fmt.Errorf("insert expense audit event (%s): %w", action, err)
	}

	return nil
}

// VerifyExpenseAuditChain walks all audit events for (groupID, expenseID) in monotonic
// seq ASC order and verifies every prev_hash link and SHA-256 event_hash.
func (s *Store) VerifyExpenseAuditChain(ctx context.Context, groupID, expenseID string) (bool, error) {
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, group_id, expense_id, actor_name_snapshot, auth_method,
		        action, changes_json, prev_hash, event_hash, created_at
		 FROM expense_audit_events
		 WHERE group_id = ? AND expense_id = ?
		 ORDER BY seq ASC`,
		groupID,
		expenseID,
	)
	if err != nil {
		return false, fmt.Errorf("query audit chain: %w", err)
	}
	defer rows.Close()

	expectedPrev := ""
	for rows.Next() {
		var (
			id, grpID, expID, actorSnap, authMethod, action, changesJSON, prevHash, eventHash, createdAt string
		)
		if err := rows.Scan(
			&id, &grpID, &expID, &actorSnap, &authMethod,
			&action, &changesJSON, &prevHash, &eventHash, &createdAt,
		); err != nil {
			return false, fmt.Errorf("scan audit chain row: %w", err)
		}
		if prevHash != expectedPrev {
			return false, nil
		}
		wantHash := computeAuditEventHash(
			prevHash,
			id,
			grpID,
			expID,
			actorSnap,
			authMethod,
			action,
			changesJSON,
			createdAt,
		)
		if eventHash == "" || eventHash != wantHash {
			return false, nil
		}
		expectedPrev = eventHash
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate audit chain: %w", err)
	}
	return true, nil
}

type auditCreatedSplit struct {
	MemberID   string `json:"member_id"`
	MemberName string `json:"member_name"`
	ShareMinor int64  `json:"share_minor"`
	InputValue *int64 `json:"input_value,omitempty"`
}

type auditExpenseCreatedChanges struct {
	Title             string              `json:"title"`
	ExpenseDate       string              `json:"expense_date"`
	PaidAmountMinor   int64               `json:"paid_amount_minor"`
	PaidCurrency      string              `json:"paid_currency"`
	SettleAmountMinor int64               `json:"settle_amount_minor"`
	SettleCurrency    string              `json:"settle_currency"`
	FXSource          string              `json:"fx_source,omitempty"`
	FXRateMicros      *int64              `json:"fx_rate_micros,omitempty"`
	PaidByMemberID    string              `json:"paid_by_member_id"`
	PaidByMemberName  string              `json:"paid_by_member_name"`
	SplitType         string              `json:"split_type"`
	SplitScope        string              `json:"split_scope"`
	ParticipantCount  int                 `json:"participant_count"`
	Splits            []auditCreatedSplit `json:"splits"`
}

type auditStringDiff struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type auditNullableStringDiff struct {
	From *string `json:"from"`
	To   *string `json:"to"`
}

type auditNullableInt64Diff struct {
	From *int64 `json:"from"`
	To   *int64 `json:"to"`
}

type auditAmountDiff struct {
	FromMinor    int64  `json:"from_minor"`
	FromCurrency string `json:"from_currency"`
	ToMinor      int64  `json:"to_minor"`
	ToCurrency   string `json:"to_currency"`
}

type auditMemberDiff struct {
	FromMemberID   string `json:"from_member_id"`
	FromMemberName string `json:"from_member_name"`
	ToMemberID     string `json:"to_member_id"`
	ToMemberName   string `json:"to_member_name"`
}

type auditSplitDiff struct {
	MemberID       string `json:"member_id"`
	MemberName     string `json:"member_name"`
	FromShareMinor *int64 `json:"from_share_minor"`
	ToShareMinor   *int64 `json:"to_share_minor"`
	FromInputValue *int64 `json:"from_input_value,omitempty"`
	ToInputValue   *int64 `json:"to_input_value,omitempty"`
}

type auditExpenseUpdatedChanges struct {
	IsFX             bool                     `json:"is_fx,omitempty"`
	Title            *auditStringDiff         `json:"title,omitempty"`
	ExpenseDate      *auditStringDiff         `json:"expense_date,omitempty"`
	PaidAmount       *auditAmountDiff         `json:"paid_amount,omitempty"`
	SettleAmount     *auditAmountDiff         `json:"settle_amount,omitempty"`
	FXSource         *auditNullableStringDiff `json:"fx_source,omitempty"`
	FXRateMicros     *auditNullableInt64Diff  `json:"fx_rate_micros,omitempty"`
	PaidBy           *auditMemberDiff         `json:"paid_by,omitempty"`
	SplitType        *auditStringDiff         `json:"split_type,omitempty"`
	SplitScope       *auditStringDiff         `json:"split_scope,omitempty"`
	Splits           []auditSplitDiff         `json:"splits,omitempty"`
	SettleCurrency   string                   `json:"settle_currency,omitempty"`
	SplitTypeCurrent string                   `json:"split_type_current,omitempty"`
}

type auditExpenseDeletedChanges struct {
	Bulk              bool   `json:"bulk"`
	Title             string `json:"title"`
	SettleAmountMinor int64  `json:"settle_amount_minor"`
	SettleCurrency    string `json:"settle_currency"`
}

type auditExpenseRestoredChanges struct {
	Title             string `json:"title"`
	SettleAmountMinor int64  `json:"settle_amount_minor"`
	SettleCurrency    string `json:"settle_currency"`
}

type auditExpenseBackfilledChanges struct {
	AddedMemberID   string           `json:"added_member_id"`
	AddedMemberName string           `json:"added_member_name"`
	Source          string           `json:"source"`
	SettleCurrency  string           `json:"settle_currency"`
	Splits          []auditSplitDiff `json:"splits"`
}

type auditSplitSettledChanges struct {
	SettlementID            string `json:"settlement_id"`
	SettlementMode          string `json:"settlement_mode"`
	FromMemberID            string `json:"from_member_id"`
	FromMemberName          string `json:"from_member_name"`
	ToMemberID              string `json:"to_member_id"`
	ToMemberName            string `json:"to_member_name"`
	AmountMinor             int64  `json:"amount_minor"`
	SettlementTotalMinor    int64  `json:"settlement_total_minor"`
	Currency                string `json:"currency"`
	PaymentMethod           string `json:"payment_method"`
	Note                    string `json:"note,omitempty"`
	SplitSettledBeforeMinor int64  `json:"split_settled_before_minor"`
	SplitSettledAfterMinor  int64  `json:"split_settled_after_minor"`
	SplitShareMinor         int64  `json:"split_share_minor"`
	IsFullySettled          bool   `json:"is_fully_settled"`
}

type auditSettlementVoidedChanges struct {
	SettlementID            string `json:"settlement_id"`
	SettlementMode          string `json:"settlement_mode"`
	FromMemberID            string `json:"from_member_id"`
	FromMemberName          string `json:"from_member_name"`
	ToMemberID              string `json:"to_member_id"`
	ToMemberName            string `json:"to_member_name"`
	AmountMinor             int64  `json:"amount_minor"`
	SettlementTotalMinor    int64  `json:"settlement_total_minor"`
	Currency                string `json:"currency"`
	PaymentMethod           string `json:"payment_method"`
	SplitSettledBeforeMinor int64  `json:"split_settled_before_minor"`
	SplitSettledAfterMinor  int64  `json:"split_settled_after_minor"`
	SplitShareMinor         int64  `json:"split_share_minor"`
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func int64PtrEqual(a, b *int64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func fxSourceToStringPtr(src *domain.FXSource) *string {
	if src == nil || *src == "" {
		return nil
	}
	s := string(*src)
	return &s
}

func buildCreatedAuditChanges(exp *domain.Expense, memberNames map[string]string) auditExpenseCreatedChanges {
	splits := make([]auditCreatedSplit, 0, len(exp.Splits))
	for _, sp := range exp.Splits {
		splits = append(splits, auditCreatedSplit{
			MemberID:   sp.MemberID,
			MemberName: memberNames[sp.MemberID],
			ShareMinor: sp.ShareMinor,
			InputValue: cloneInt64Ptr(sp.InputValueMinor),
		})
	}
	sort.Slice(splits, func(i, j int) bool {
		ni := strings.ToLower(splits[i].MemberName)
		nj := strings.ToLower(splits[j].MemberName)
		if ni != nj {
			return ni < nj
		}
		if splits[i].MemberName != splits[j].MemberName {
			return splits[i].MemberName < splits[j].MemberName
		}
		return splits[i].MemberID < splits[j].MemberID
	})

	fxSource := ""
	if exp.FXSource != nil {
		fxSource = string(*exp.FXSource)
	}

	return auditExpenseCreatedChanges{
		Title:             exp.Title,
		ExpenseDate:       exp.ExpenseDate,
		PaidAmountMinor:   exp.PaidAmountMinor,
		PaidCurrency:      exp.PaidCurrency,
		SettleAmountMinor: exp.SettleAmountMinor,
		SettleCurrency:    exp.SettleCurrency,
		FXSource:          fxSource,
		FXRateMicros:      cloneInt64Ptr(exp.FXRateMicros),
		PaidByMemberID:    exp.PaidByMemberID,
		PaidByMemberName:  memberNames[exp.PaidByMemberID],
		SplitType:         string(exp.SplitType),
		SplitScope:        string(exp.SplitScope),
		ParticipantCount:  len(splits),
		Splits:            splits,
	}
}

func computeExpenseUpdateChanges(
	before *domain.Expense,
	beforeSplits []domain.ExpenseSplit,
	after *domain.Expense,
	afterSplits []domain.ExpenseSplit,
	memberNames map[string]string,
) (auditExpenseUpdatedChanges, bool) {
	var changes auditExpenseUpdatedChanges
	changed := false

	if before.Title != after.Title {
		changes.Title = &auditStringDiff{From: before.Title, To: after.Title}
		changed = true
	}
	if before.ExpenseDate != after.ExpenseDate {
		changes.ExpenseDate = &auditStringDiff{From: before.ExpenseDate, To: after.ExpenseDate}
		changed = true
	}
	if before.PaidAmountMinor != after.PaidAmountMinor || before.PaidCurrency != after.PaidCurrency {
		changes.PaidAmount = &auditAmountDiff{
			FromMinor:    before.PaidAmountMinor,
			FromCurrency: before.PaidCurrency,
			ToMinor:      after.PaidAmountMinor,
			ToCurrency:   after.PaidCurrency,
		}
		changed = true
	}
	if before.SettleAmountMinor != after.SettleAmountMinor || before.SettleCurrency != after.SettleCurrency {
		changes.SettleAmount = &auditAmountDiff{
			FromMinor:    before.SettleAmountMinor,
			FromCurrency: before.SettleCurrency,
			ToMinor:      after.SettleAmountMinor,
			ToCurrency:   after.SettleCurrency,
		}
		changed = true
	}
	if !fxSourceEqual(before.FXSource, after.FXSource) {
		changes.FXSource = &auditNullableStringDiff{
			From: fxSourceToStringPtr(before.FXSource),
			To:   fxSourceToStringPtr(after.FXSource),
		}
		changed = true
	}
	if !int64PtrEqual(before.FXRateMicros, after.FXRateMicros) {
		changes.FXRateMicros = &auditNullableInt64Diff{
			From: cloneInt64Ptr(before.FXRateMicros),
			To:   cloneInt64Ptr(after.FXRateMicros),
		}
		changed = true
	}
	if before.PaidByMemberID != after.PaidByMemberID {
		changes.PaidBy = &auditMemberDiff{
			FromMemberID:   before.PaidByMemberID,
			FromMemberName: memberNames[before.PaidByMemberID],
			ToMemberID:     after.PaidByMemberID,
			ToMemberName:   memberNames[after.PaidByMemberID],
		}
		changed = true
	}
	if before.SplitType != after.SplitType {
		changes.SplitType = &auditStringDiff{From: string(before.SplitType), To: string(after.SplitType)}
		changed = true
	}
	if before.SplitScope != after.SplitScope {
		changes.SplitScope = &auditStringDiff{From: string(before.SplitScope), To: string(after.SplitScope)}
		changed = true
	}

	splitDiffs, hasInputDiff := computeSplitDiffs(beforeSplits, afterSplits, memberNames)
	if len(splitDiffs) > 0 {
		changes.Splits = splitDiffs
		changes.SettleCurrency = after.SettleCurrency
		if hasInputDiff {
			changes.SplitTypeCurrent = string(after.SplitType)
		}
		changed = true
	}

	if changed && (before.PaidCurrency != before.SettleCurrency || after.PaidCurrency != after.SettleCurrency) {
		changes.IsFX = true
	}

	return changes, changed
}

func computeSplitDiffs(
	beforeSplits []domain.ExpenseSplit,
	afterSplits []domain.ExpenseSplit,
	memberNames map[string]string,
) ([]auditSplitDiff, bool) {
	beforeMap := make(map[string]domain.ExpenseSplit, len(beforeSplits))
	memberIDs := make(map[string]struct{}, len(beforeSplits)+len(afterSplits))
	for _, sp := range beforeSplits {
		beforeMap[sp.MemberID] = sp
		memberIDs[sp.MemberID] = struct{}{}
	}

	afterMap := make(map[string]domain.ExpenseSplit, len(afterSplits))
	for _, sp := range afterSplits {
		afterMap[sp.MemberID] = sp
		memberIDs[sp.MemberID] = struct{}{}
	}

	diffs := make([]auditSplitDiff, 0)
	hasInputDiff := false
	for memberID := range memberIDs {
		oldSp, hadOld := beforeMap[memberID]
		newSp, hasNew := afterMap[memberID]
		inputChanged := !int64PtrEqual(oldSp.InputValueMinor, newSp.InputValueMinor)
		if hadOld && hasNew && oldSp.ShareMinor == newSp.ShareMinor && !inputChanged {
			continue
		}
		var fromSharePtr, toSharePtr *int64
		if hadOld {
			v := oldSp.ShareMinor
			fromSharePtr = &v
		}
		if hasNew {
			v := newSp.ShareMinor
			toSharePtr = &v
		}
		var fromInputPtr, toInputPtr *int64
		if inputChanged || (!hadOld && newSp.InputValueMinor != nil) || (!hasNew && oldSp.InputValueMinor != nil) {
			if hadOld {
				fromInputPtr = cloneInt64Ptr(oldSp.InputValueMinor)
			}
			if hasNew {
				toInputPtr = cloneInt64Ptr(newSp.InputValueMinor)
			}
			if fromInputPtr != nil || toInputPtr != nil {
				hasInputDiff = true
			}
		}
		diffs = append(diffs, auditSplitDiff{
			MemberID:       memberID,
			MemberName:     memberNames[memberID],
			FromShareMinor: fromSharePtr,
			ToShareMinor:   toSharePtr,
			FromInputValue: fromInputPtr,
			ToInputValue:   toInputPtr,
		})
	}

	sort.Slice(diffs, func(i, j int) bool {
		ni := strings.ToLower(diffs[i].MemberName)
		nj := strings.ToLower(diffs[j].MemberName)
		if ni != nj {
			return ni < nj
		}
		if diffs[i].MemberName != diffs[j].MemberName {
			return diffs[i].MemberName < diffs[j].MemberName
		}
		return diffs[i].MemberID < diffs[j].MemberID
	})

	return diffs, hasInputDiff
}

const selectAuditEventColumns = `
SELECT e.seq, e.id, e.group_id, e.expense_id, e.actor_user_id, e.actor_member_id,
       COALESCE(NULLIF(gm.display_name, ''), NULLIF(e.actor_name_snapshot, ''), NULLIF(u.name, ''), 'Unknown') AS actor_name,
       e.auth_method, e.action, e.changes_json, e.created_at
FROM expense_audit_events e
LEFT JOIN group_members gm ON gm.id = e.actor_member_id
LEFT JOIN users u ON u.id = e.actor_user_id`

func scanAuditEventRows(rows *sql.Rows) ([]domain.ExpenseAuditEvent, error) {
	events := make([]domain.ExpenseAuditEvent, 0)
	for rows.Next() {
		var (
			ev            domain.ExpenseAuditEvent
			actorUserID   sql.NullString
			actorMemberID sql.NullString
			changesRaw    string
			createdAtRaw  any
		)
		if err := rows.Scan(
			&ev.Seq,
			&ev.ID,
			&ev.GroupID,
			&ev.ExpenseID,
			&actorUserID,
			&actorMemberID,
			&ev.ActorName,
			&ev.AuthMethod,
			&ev.Action,
			&changesRaw,
			&createdAtRaw,
		); err != nil {
			return nil, fmt.Errorf("scan expense audit event: %w", err)
		}
		if actorUserID.Valid {
			v := actorUserID.String
			ev.ActorUserID = &v
		}
		if actorMemberID.Valid {
			v := actorMemberID.String
			ev.ActorMemberID = &v
		}
		trimmed := strings.TrimSpace(changesRaw)
		if trimmed == "" {
			trimmed = "{}"
		}
		ev.Changes = json.RawMessage(trimmed)
		var err error
		ev.CreatedAt, err = parseStoreTime(createdAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse expense audit event created_at: %w", err)
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expense audit events: %w", err)
	}
	return events, nil
}

// GetExpenseHistoryPage verifies group existence, caller membership, and expense ownership,
// then fetches a consistent snapshot page of audit events inside a single read-only transaction.
// Results are ordered strictly by seq DESC. When beforeSeq is set, cursor pagination fetches
// events with seq < *beforeSeq (stable under concurrent inserts).
func (s *Store) GetExpenseHistoryPage(
	ctx context.Context,
	groupID, expenseID, callerUserID string,
	limit, offset int,
	beforeSeq *int64,
) (*ExpenseHistoryPage, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin expense history read tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var groupCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM groups WHERE id = ?`, groupID).Scan(&groupCount); err != nil {
		return nil, fmt.Errorf("check group exists for history: %w", err)
	}
	if groupCount == 0 {
		return nil, ErrExpenseGroupNotFound
	}

	var memberCount int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM group_members WHERE group_id = ? AND user_id = ? AND access_scope = 'group'`,
		groupID,
		callerUserID,
	).Scan(&memberCount); err != nil {
		return nil, fmt.Errorf("check group membership for history: %w", err)
	}
	if memberCount == 0 {
		return nil, ErrExpenseForbidden
	}

	var expGroupID string
	if err := tx.QueryRowContext(ctx, `SELECT group_id FROM expenses WHERE id = ?`, expenseID).Scan(&expGroupID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrExpenseNotFound
		}
		return nil, fmt.Errorf("check expense for history: %w", err)
	}
	if expGroupID != groupID {
		return nil, ErrExpenseNotFound
	}

	var total int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM expense_audit_events WHERE group_id = ? AND expense_id = ?`,
		groupID,
		expenseID,
	).Scan(&total); err != nil {
		return nil, fmt.Errorf("count expense audit events: %w", err)
	}

	var rows *sql.Rows
	if beforeSeq != nil {
		rows, err = tx.QueryContext(
			ctx,
			selectAuditEventColumns+`
			 WHERE e.group_id = ? AND e.expense_id = ? AND e.seq < ?
			 ORDER BY e.seq DESC
			 LIMIT ?`,
			groupID,
			expenseID,
			*beforeSeq,
			limit+1,
		)
	} else {
		rows, err = tx.QueryContext(
			ctx,
			selectAuditEventColumns+`
			 WHERE e.group_id = ? AND e.expense_id = ?
			 ORDER BY e.seq DESC
			 LIMIT ? OFFSET ?`,
			groupID,
			expenseID,
			limit+1,
			offset,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("query expense audit events page: %w", err)
	}
	defer rows.Close()

	events, err := scanAuditEventRows(rows)
	if err != nil {
		return nil, err
	}

	hasMore := len(events) > limit
	if hasMore {
		events = events[:limit]
	}

	var nextBeforeSeq *int64
	if hasMore && len(events) > 0 {
		lastSeq := events[len(events)-1].Seq
		nextBeforeSeq = &lastSeq
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit expense history read tx: %w", err)
	}

	return &ExpenseHistoryPage{
		Events:        events,
		Total:         total,
		HasMore:       hasMore,
		NextBeforeSeq: nextBeforeSeq,
	}, nil
}

// ListExpenseAuditEvents returns paginated audit events for a single expense,
// ordered strictly by seq DESC, along with the total count.
func (s *Store) ListExpenseAuditEvents(
	ctx context.Context,
	groupID, expenseID string,
	limit, offset int,
) ([]domain.ExpenseAuditEvent, int, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	var total int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM expense_audit_events WHERE group_id = ? AND expense_id = ?`,
		groupID,
		expenseID,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count expense audit events: %w", err)
	}

	rows, err := s.db.QueryContext(
		ctx,
		selectAuditEventColumns+`
		 WHERE e.group_id = ? AND e.expense_id = ?
		 ORDER BY e.seq DESC
		 LIMIT ? OFFSET ?`,
		groupID,
		expenseID,
		limit,
		offset,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("list expense audit events: %w", err)
	}
	defer rows.Close()

	events, err := scanAuditEventRows(rows)
	if err != nil {
		return nil, 0, err
	}

	return events, total, nil
}
