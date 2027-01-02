package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// MaxReceiptSizeBytes caps stored receipt image blobs at 5 MB.
const MaxReceiptSizeBytes int64 = 5 * 1024 * 1024

// MaxPendingReceiptsPerUser caps how many unattached (expense_id IS NULL) receipt blobs
// a single user can hold simultaneously before older orphans expire or are attached.
const MaxPendingReceiptsPerUser = 100

const pendingReceiptOrphanTTL = 24 * time.Hour

var storeMaxReceiptBytes sync.Map // map[*Store]int64

// SetMaxReceiptBytes configures the maximum allowed receipt blob size for this store,
// clamped to (0, MaxReceiptSizeBytes] (5 MiB). Non-positive values reset to MaxReceiptSizeBytes.
func (s *Store) SetMaxReceiptBytes(n int64) {
	if s == nil {
		return
	}
	if n <= 0 || n > MaxReceiptSizeBytes {
		n = MaxReceiptSizeBytes
	}
	storeMaxReceiptBytes.Store(s, n)
}

// MaxReceiptBytes returns the configured maximum allowed receipt blob size for this store.
func (s *Store) MaxReceiptBytes() int64 {
	if s == nil {
		return MaxReceiptSizeBytes
	}
	if v, ok := storeMaxReceiptBytes.Load(s); ok {
		if n, ok := v.(int64); ok && n > 0 && n <= MaxReceiptSizeBytes {
			return n
		}
	}
	return MaxReceiptSizeBytes
}

// Sentinel errors returned by receipt storage operations.
var (
	ErrReceiptNotFound        = errors.New("receipt not found")
	ErrReceiptForbidden       = errors.New("receipt does not belong to user")
	ErrReceiptTooLarge        = errors.New("receipt image exceeds maximum allowed size")
	ErrReceiptInvalidData     = errors.New("receipt image data and content type are required")
	ErrReceiptAlreadyAttached = errors.New("receipt is already attached to another expense")
	ErrReceiptConflict        = errors.New("expense receipt changed since last read")
	ErrTooManyPendingReceipts = errors.New("too many unattached receipt uploads")
)

// ReceiptBlobStore abstracts persistence of uploaded receipt images and AI extraction
// metadata so storage can be swapped (e.g., SQLite BLOB -> S3/R2) without changing callers.
type ReceiptBlobStore interface {
	SaveReceipt(ctx context.Context, receipt *domain.ExpenseReceipt) (*domain.ExpenseReceipt, error)
	GetReceipt(ctx context.Context, receiptID string) (*domain.ExpenseReceipt, error)
	GetReceiptImage(ctx context.Context, receiptID string) (imageData []byte, contentType string, err error)
	AttachReceiptToExpense(ctx context.Context, receiptID, expenseID, groupID, actorUserID string) error
}

// Compile-time check that *Store implements ReceiptBlobStore.
var _ ReceiptBlobStore = (*Store)(nil)

// CheckPendingReceiptCapacity verifies that uploadedBy is below MaxPendingReceiptsPerUser
// (reclaiming expired unattached orphans for that user if needed) without persisting a row.
func (s *Store) CheckPendingReceiptCapacity(ctx context.Context, uploadedBy string) error {
	uploadedBy = strings.TrimSpace(uploadedBy)
	if uploadedBy == "" {
		return ErrReceiptInvalidData
	}
	var pendingCount int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM expense_receipts WHERE uploaded_by = ? AND expense_id IS NULL`,
		uploadedBy,
	).Scan(&pendingCount); err != nil {
		return fmt.Errorf("count pending receipts: %w", err)
	}
	if pendingCount < MaxPendingReceiptsPerUser {
		return nil
	}
	cutoff := time.Now().UTC().Truncate(time.Second).Add(-pendingReceiptOrphanTTL)
	if _, err := s.db.ExecContext(
		ctx,
		`DELETE FROM expense_receipts
		 WHERE uploaded_by = ?
		   AND expense_id IS NULL
		   AND datetime(created_at) < datetime(?)`,
		uploadedBy,
		formatStoreTime(cutoff),
	); err != nil {
		return fmt.Errorf("reclaim expired pending receipts: %w", err)
	}
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM expense_receipts WHERE uploaded_by = ? AND expense_id IS NULL`,
		uploadedBy,
	).Scan(&pendingCount); err != nil {
		return fmt.Errorf("recount pending receipts: %w", err)
	}
	if pendingCount >= MaxPendingReceiptsPerUser {
		return ErrTooManyPendingReceipts
	}
	return nil
}

// SaveReceipt persists a receipt image blob and optional extraction JSON in expense_receipts.
func (s *Store) SaveReceipt(ctx context.Context, receipt *domain.ExpenseReceipt) (*domain.ExpenseReceipt, error) {
	if receipt == nil {
		return nil, ErrReceiptInvalidData
	}
	contentType := strings.TrimSpace(receipt.ContentType)
	uploadedBy := strings.TrimSpace(receipt.UploadedBy)
	if contentType == "" || uploadedBy == "" || len(receipt.ImageData) == 0 {
		return nil, ErrReceiptInvalidData
	}

	sizeBytes := int64(len(receipt.ImageData))
	if sizeBytes > s.MaxReceiptBytes() {
		return nil, ErrReceiptTooLarge
	}

	id := strings.TrimSpace(receipt.ID)
	if id == "" {
		id = NewID("rcp")
	}
	now := time.Now().UTC().Truncate(time.Second)
	createdAt := receipt.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}

	var expenseIDVal, groupIDVal, extractionVal any
	if receipt.ExpenseID != nil && strings.TrimSpace(*receipt.ExpenseID) != "" {
		v := strings.TrimSpace(*receipt.ExpenseID)
		expenseIDVal = v
	}
	if receipt.GroupID != nil && strings.TrimSpace(*receipt.GroupID) != "" {
		v := strings.TrimSpace(*receipt.GroupID)
		groupIDVal = v
	}
	if receipt.ExtractionJSON != nil {
		extractionVal = *receipt.ExtractionJSON
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin save receipt tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if expenseIDVal == nil {
		var pendingCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM expense_receipts WHERE uploaded_by = ? AND expense_id IS NULL`,
			uploadedBy,
		).Scan(&pendingCount); err != nil {
			return nil, fmt.Errorf("count pending receipts: %w", err)
		}
		if pendingCount >= MaxPendingReceiptsPerUser {
			// Opportunistically reclaim expired orphans for this user before rejecting.
			cutoff := now.Add(-pendingReceiptOrphanTTL)
			if _, err := tx.ExecContext(
				ctx,
				`DELETE FROM expense_receipts
				 WHERE uploaded_by = ?
				   AND expense_id IS NULL
				   AND datetime(created_at) < datetime(?)`,
				uploadedBy,
				formatStoreTime(cutoff),
			); err != nil {
				return nil, fmt.Errorf("reclaim expired pending receipts: %w", err)
			}
			if err := tx.QueryRowContext(
				ctx,
				`SELECT COUNT(*) FROM expense_receipts WHERE uploaded_by = ? AND expense_id IS NULL`,
				uploadedBy,
			).Scan(&pendingCount); err != nil {
				return nil, fmt.Errorf("recount pending receipts: %w", err)
			}
			if pendingCount >= MaxPendingReceiptsPerUser {
				return nil, ErrTooManyPendingReceipts
			}
		}
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO expense_receipts (
			id, expense_id, group_id, uploaded_by, content_type,
			size_bytes, image_data, extraction_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id,
		expenseIDVal,
		groupIDVal,
		uploadedBy,
		contentType,
		sizeBytes,
		receipt.ImageData,
		extractionVal,
		formatStoreTime(createdAt),
	); err != nil {
		return nil, fmt.Errorf("insert expense receipt: %w", err)
	}

	saved, err := getReceiptWithExec(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit save receipt tx: %w", err)
	}
	return saved, nil
}

// GetReceipt fetches receipt metadata (without loading the image BLOB) by receiptID.
func (s *Store) GetReceipt(ctx context.Context, receiptID string) (*domain.ExpenseReceipt, error) {
	return getReceiptWithExec(ctx, s.readDB, receiptID)
}

func getReceiptWithExec(ctx context.Context, exec queryExecutor, receiptID string) (*domain.ExpenseReceipt, error) {
	receiptID = strings.TrimSpace(receiptID)
	if receiptID == "" {
		return nil, ErrReceiptNotFound
	}
	row := exec.QueryRowContext(
		ctx,
		`SELECT id, expense_id, group_id, uploaded_by, content_type, size_bytes, extraction_json, created_at
		 FROM expense_receipts
		 WHERE id = ?`,
		receiptID,
	)
	rcp, err := scanReceiptMetadataRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrReceiptNotFound
		}
		return nil, fmt.Errorf("get expense receipt: %w", err)
	}
	return rcp, nil
}

// GetReceiptByExpenseID returns the most recent receipt attached to expenseID, or ErrReceiptNotFound.
func (s *Store) GetReceiptByExpenseID(ctx context.Context, expenseID string) (*domain.ExpenseReceipt, error) {
	expenseID = strings.TrimSpace(expenseID)
	if expenseID == "" {
		return nil, ErrReceiptNotFound
	}
	row := s.readDB.QueryRowContext(
		ctx,
		`SELECT id, expense_id, group_id, uploaded_by, content_type, size_bytes, extraction_json, created_at
		 FROM expense_receipts
		 WHERE expense_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT 1`,
		expenseID,
	)
	rcp, err := scanReceiptMetadataRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrReceiptNotFound
		}
		return nil, fmt.Errorf("get expense receipt by expense_id: %w", err)
	}
	return rcp, nil
}

// GetReceiptImage loads the binary image data and MIME content type for receiptID.
func (s *Store) GetReceiptImage(ctx context.Context, receiptID string) ([]byte, string, error) {
	receiptID = strings.TrimSpace(receiptID)
	if receiptID == "" {
		return nil, "", ErrReceiptNotFound
	}
	var (
		data        []byte
		contentType string
	)
	err := s.readDB.QueryRowContext(
		ctx,
		`SELECT image_data, content_type FROM expense_receipts WHERE id = ?`,
		receiptID,
	).Scan(&data, &contentType)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", ErrReceiptNotFound
		}
		return nil, "", fmt.Errorf("get receipt image: %w", err)
	}
	return data, contentType, nil
}

// AttachReceiptToExpense links an existing receipt to expenseID and groupID after
// verifying ownership (when actorUserID is provided) and preventing cross-expense theft.
func (s *Store) AttachReceiptToExpense(ctx context.Context, receiptID, expenseID, groupID, actorUserID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin attach receipt tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := attachReceiptToExpenseTx(ctx, tx, receiptID, expenseID, groupID, actorUserID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit attach receipt tx: %w", err)
	}
	return nil
}

func attachReceiptToExpenseTx(ctx context.Context, tx *sql.Tx, receiptID, expenseID, groupID, actorUserID string) error {
	rcp, err := getReceiptWithExec(ctx, tx, receiptID)
	if err != nil {
		return err
	}

	if rcp.ExpenseID != nil && *rcp.ExpenseID != "" && *rcp.ExpenseID != expenseID {
		return ErrReceiptAlreadyAttached
	}

	actorUserID = strings.TrimSpace(actorUserID)
	alreadySameExpense := rcp.ExpenseID != nil && *rcp.ExpenseID == expenseID
	if actorUserID != "" && rcp.UploadedBy != actorUserID && !alreadySameExpense {
		return ErrReceiptForbidden
	}

	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM expense_receipts WHERE expense_id = ? AND id != ?`,
		expenseID,
		rcp.ID,
	); err != nil {
		return fmt.Errorf("remove superseded receipts on expense %s: %w", expenseID, err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expense_receipts SET expense_id = ?, group_id = ? WHERE id = ?`,
		expenseID,
		groupID,
		rcp.ID,
	); err != nil {
		return fmt.Errorf("attach receipt %s to expense %s: %w", rcp.ID, expenseID, err)
	}
	return nil
}

// UpdateReceiptExtraction stores or updates the cached AI extraction JSON for receiptID.
func (s *Store) UpdateReceiptExtraction(ctx context.Context, receiptID, extractionJSON string) error {
	receiptID = strings.TrimSpace(receiptID)
	if receiptID == "" {
		return ErrReceiptNotFound
	}
	res, err := s.db.ExecContext(
		ctx,
		`UPDATE expense_receipts SET extraction_json = ? WHERE id = ?`,
		extractionJSON,
		receiptID,
	)
	if err != nil {
		return fmt.Errorf("update receipt extraction: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check updated receipt extraction rows: %w", err)
	}
	if rows == 0 {
		return ErrReceiptNotFound
	}
	return nil
}

func requireFullGroupMemberTx(ctx context.Context, tx *sql.Tx, groupID, actorUserID string) error {
	actorUserID = strings.TrimSpace(actorUserID)
	if actorUserID == "" {
		return nil
	}
	var exists int
	err := tx.QueryRowContext(
		ctx,
		`SELECT 1 FROM group_members WHERE group_id = ? AND user_id = ? AND access_scope = 'group' LIMIT 1`,
		groupID,
		actorUserID,
	).Scan(&exists)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrForbidden
		}
		return fmt.Errorf("verify group membership: %w", err)
	}
	return nil
}

// SetExpenseReceipt attaches or replaces the receipt on an active expense in one transaction,
// updates expenses.updated_at, and records a sanitized "updated" audit event ("added" or "replaced").
// When expectedReceiptID is non-nil, the mutation fails with ErrReceiptConflict unless the expense's
// currently attached receipt ID ("" when none) equals *expectedReceiptID.
func (s *Store) SetExpenseReceipt(ctx context.Context, expenseID, groupID, receiptID, actorUserID string, expectedReceiptID *string) (*domain.Expense, error) {
	expenseID = strings.TrimSpace(expenseID)
	groupID = strings.TrimSpace(groupID)
	receiptID = strings.TrimSpace(receiptID)
	if expenseID == "" {
		return nil, ErrExpenseNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin set expense receipt tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var expGroupID string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT group_id FROM expenses WHERE id = ? AND deleted_at IS NULL`,
		expenseID,
	).Scan(&expGroupID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrExpenseNotFound
		}
		return nil, fmt.Errorf("load expense for set receipt: %w", err)
	}
	if groupID != "" && expGroupID != groupID {
		return nil, ErrExpenseNotFound
	}
	if err := requireFullGroupMemberTx(ctx, tx, expGroupID, actorUserID); err != nil {
		return nil, err
	}

	var existingReceiptID string
	err = tx.QueryRowContext(
		ctx,
		`SELECT id FROM expense_receipts WHERE expense_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`,
		expenseID,
	).Scan(&existingReceiptID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("check existing expense receipt: %w", err)
	}
	hadReceipt := err == nil
	if expectedReceiptID != nil && strings.TrimSpace(*expectedReceiptID) != existingReceiptID {
		return nil, ErrReceiptConflict
	}
	sameReceipt := hadReceipt && existingReceiptID == receiptID

	if err := attachReceiptToExpenseTx(ctx, tx, receiptID, expenseID, expGroupID, actorUserID); err != nil {
		return nil, err
	}

	if !sameReceipt {
		now := time.Now().UTC().Truncate(time.Second)
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE expenses SET updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
			formatStoreTime(now),
			expenseID,
		); err != nil {
			return nil, fmt.Errorf("touch expense updated_at on receipt attach: %w", err)
		}

		receiptAction := "added"
		if hadReceipt {
			receiptAction = "replaced"
		}
		actor := auditActorForMutation(ctx, actorUserID)
		if err := insertAuditEventTx(
			ctx,
			tx,
			expGroupID,
			expenseID,
			actor,
			domain.AuditActionUpdated,
			auditExpenseUpdatedChanges{Receipt: receiptAction},
			now,
		); err != nil {
			return nil, err
		}
	}

	updated, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit set expense receipt tx: %w", err)
	}
	return updated, nil
}

// DeleteExpenseReceipt removes any receipt attached to an active expense in one transaction.
// When expectedReceiptID is non-nil, the mutation fails with ErrReceiptConflict unless the expense's
// currently attached receipt ID ("" when none) equals *expectedReceiptID.
// When a receipt was removed, it updates expenses.updated_at and records a sanitized "updated"
// audit event with {"receipt": "removed"}.
func (s *Store) DeleteExpenseReceipt(ctx context.Context, expenseID, groupID, actorUserID string, expectedReceiptID *string) (*domain.Expense, error) {
	expenseID = strings.TrimSpace(expenseID)
	groupID = strings.TrimSpace(groupID)
	if expenseID == "" {
		return nil, ErrExpenseNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin delete expense receipt tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var expGroupID string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT group_id FROM expenses WHERE id = ? AND deleted_at IS NULL`,
		expenseID,
	).Scan(&expGroupID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrExpenseNotFound
		}
		return nil, fmt.Errorf("load expense for delete receipt: %w", err)
	}
	if groupID != "" && expGroupID != groupID {
		return nil, ErrExpenseNotFound
	}
	if err := requireFullGroupMemberTx(ctx, tx, expGroupID, actorUserID); err != nil {
		return nil, err
	}

	if expectedReceiptID != nil {
		var existingReceiptID string
		err = tx.QueryRowContext(
			ctx,
			`SELECT id FROM expense_receipts WHERE expense_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`,
			expenseID,
		).Scan(&existingReceiptID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("check existing expense receipt: %w", err)
		}
		if strings.TrimSpace(*expectedReceiptID) != existingReceiptID {
			return nil, ErrReceiptConflict
		}
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM expense_receipts WHERE expense_id = ?`, expenseID)
	if err != nil {
		return nil, fmt.Errorf("delete expense receipt: %w", err)
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("check deleted expense receipt rows: %w", err)
	}

	if deleted > 0 {
		now := time.Now().UTC().Truncate(time.Second)
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE expenses SET updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
			formatStoreTime(now),
			expenseID,
		); err != nil {
			return nil, fmt.Errorf("touch expense updated_at on receipt delete: %w", err)
		}

		actor := auditActorForMutation(ctx, actorUserID)
		if err := insertAuditEventTx(
			ctx,
			tx,
			expGroupID,
			expenseID,
			actor,
			domain.AuditActionUpdated,
			auditExpenseUpdatedChanges{Receipt: "removed"},
			now,
		); err != nil {
			return nil, err
		}
	}

	updated, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit delete expense receipt tx: %w", err)
	}
	return updated, nil
}

// PurgeOrphanedReceipts deletes unattached (expense_id IS NULL) receipt blobs whose
// created_at timestamp is older than olderThan, returning the number of deleted rows.
func (s *Store) PurgeOrphanedReceipts(ctx context.Context, olderThan time.Duration) (int64, error) {
	if olderThan < 0 {
		olderThan = 0
	}
	cutoff := time.Now().UTC().Add(-olderThan)
	res, err := s.db.ExecContext(
		ctx,
		`DELETE FROM expense_receipts
		 WHERE expense_id IS NULL
		   AND datetime(created_at) < datetime(?)`,
		formatStoreTime(cutoff),
	)
	if err != nil {
		return 0, fmt.Errorf("purge orphaned receipts: %w", err)
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("check purged orphaned receipts: %w", err)
	}
	return deleted, nil
}

func scanReceiptMetadataRow(scanner expenseScanner) (*domain.ExpenseReceipt, error) {
	var (
		rcp            domain.ExpenseReceipt
		expenseID      sql.NullString
		groupID        sql.NullString
		extractionJSON sql.NullString
		createdAtRaw   any
	)
	if err := scanner.Scan(
		&rcp.ID,
		&expenseID,
		&groupID,
		&rcp.UploadedBy,
		&rcp.ContentType,
		&rcp.SizeBytes,
		&extractionJSON,
		&createdAtRaw,
	); err != nil {
		return nil, err
	}
	if expenseID.Valid {
		v := expenseID.String
		rcp.ExpenseID = &v
	}
	if groupID.Valid {
		v := groupID.String
		rcp.GroupID = &v
	}
	if extractionJSON.Valid {
		v := extractionJSON.String
		rcp.ExtractionJSON = &v
	}
	var err error
	rcp.CreatedAt, err = parseStoreTime(createdAtRaw)
	if err != nil {
		return nil, fmt.Errorf("parse receipt created_at: %w", err)
	}
	return &rcp, nil
}
