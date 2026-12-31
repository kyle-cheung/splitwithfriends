package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
)

const (
	handoffSessionTTL         = 10 * time.Minute
	handoffMaxPerUser         = 5
	handoffMaxGlobal          = 200
	handoffMaxTotalImageBytes = 100 * 1024 * 1024
	handoffTokenByteLength    = 24 // 192 bits of entropy

	handoffStatusWaiting   = "waiting"
	handoffStatusConnected = "connected"
	handoffStatusUploaded  = "uploaded"
	handoffStatusExpired   = "expired"
)

var (
	errHandoffNotFound     = errors.New("handoff not found")
	errHandoffForbidden    = errors.New("handoff forbidden")
	errHandoffExpired      = errors.New("handoff expired")
	errHandoffAlreadyUsed  = errors.New("handoff already used")
	errHandoffNoImage      = errors.New("handoff has no image")
	errHandoffBufferFull   = errors.New("handoff image buffer full")
	errHandoffCapacityFull = errors.New("too many active handoff sessions")
)

type handoffSession struct {
	ID          string
	TokenHash   string
	UserID      string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	Status      string
	ImageData   []byte
	ContentType string
	expireTimer *time.Timer
}

type handoffSnapshot struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	ExpiresAt   string `json:"expires_at"`
	TTLSeconds  int    `json:"ttl_seconds"`
	ContentType string `json:"content_type,omitempty"`
	ByteSize    int    `json:"byte_size,omitempty"`
}

func (s *handoffSession) snapshot(now time.Time) handoffSnapshot {
	remaining := int(s.ExpiresAt.Sub(now).Seconds())
	if remaining < 0 {
		remaining = 0
	}
	status := s.Status
	if now.After(s.ExpiresAt) {
		status = handoffStatusExpired
		remaining = 0
	}
	return handoffSnapshot{
		ID:          s.ID,
		Status:      status,
		ExpiresAt:   s.ExpiresAt.UTC().Format(time.RFC3339),
		TTLSeconds:  remaining,
		ContentType: s.ContentType,
		ByteSize:    len(s.ImageData),
	}
}

// handoffStore holds ephemeral, single-use desktop-to-phone photo mailbox sessions in memory.
// Tokens are stored only as SHA-256 hashes; each session schedules an expiry timer so
// abandoned or failed photos are wiped promptly from RAM even on an idle server.
type handoffStore struct {
	mu          sync.Mutex
	byID        map[string]*handoffSession
	byTokenHash map[string]*handoffSession
	ttl         time.Duration
	nowFunc     func() time.Time
}

func newHandoffStore() *handoffStore {
	return &handoffStore{
		byID:        make(map[string]*handoffSession),
		byTokenHash: make(map[string]*handoffSession),
		ttl:         handoffSessionTTL,
		nowFunc:     time.Now,
	}
}

func hashHandoffToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func generateHandoffSecret() (string, error) {
	buf := make([]byte, handoffTokenByteLength)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func generateHandoffID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "hnd_" + hex.EncodeToString(buf), nil
}

func (m *handoffStore) deleteSessionLocked(sess *handoffSession) {
	if sess == nil {
		return
	}
	if sess.expireTimer != nil {
		sess.expireTimer.Stop()
		sess.expireTimer = nil
	}
	sess.ImageData = nil
	sess.ContentType = ""
	delete(m.byID, sess.ID)
	if sess.TokenHash != "" {
		delete(m.byTokenHash, sess.TokenHash)
	}
}

func (m *handoffStore) expireSession(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess, ok := m.byID[id]; ok {
		m.deleteSessionLocked(sess)
	}
}

func (m *handoffStore) gcLocked(now time.Time) {
	for _, sess := range m.byID {
		if now.After(sess.ExpiresAt) {
			m.deleteSessionLocked(sess)
		}
	}
}

func (m *handoffStore) bufferedBytesLocked() int64 {
	var total int64
	for _, sess := range m.byID {
		total += int64(len(sess.ImageData))
	}
	return total
}

func (m *handoffStore) Create(userID string) (string, string, handoffSnapshot, error) {
	id, err := generateHandoffID()
	if err != nil {
		return "", "", handoffSnapshot{}, err
	}
	rawToken, err := generateHandoffSecret()
	if err != nil {
		return "", "", handoffSnapshot{}, err
	}
	tokenHash := hashHandoffToken(rawToken)
	now := m.nowFunc().UTC()

	m.mu.Lock()
	defer m.mu.Unlock()

	m.gcLocked(now)

	// Keep at most handoffMaxPerUser active sessions per user by evicting the oldest.
	for {
		var userCount int
		var oldest *handoffSession
		for _, s := range m.byID {
			if s.UserID != userID {
				continue
			}
			userCount++
			if oldest == nil || s.CreatedAt.Before(oldest.CreatedAt) {
				oldest = s
			}
		}
		if userCount < handoffMaxPerUser || oldest == nil {
			break
		}
		m.deleteSessionLocked(oldest)
	}

	if len(m.byID) >= handoffMaxGlobal {
		return "", "", handoffSnapshot{}, errHandoffCapacityFull
	}

	ttl := m.ttl
	if ttl <= 0 {
		ttl = handoffSessionTTL
	}
	sess := &handoffSession{
		ID:        id,
		TokenHash: tokenHash,
		UserID:    userID,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
		Status:    handoffStatusWaiting,
	}
	sess.expireTimer = time.AfterFunc(ttl, func() {
		m.expireSession(id)
	})
	m.byID[id] = sess
	m.byTokenHash[tokenHash] = sess

	return id, rawToken, sess.snapshot(now), nil
}

func (m *handoffStore) GetForUser(id, userID string) (handoffSnapshot, error) {
	now := m.nowFunc().UTC()

	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.byID[id]
	if !ok {
		return handoffSnapshot{}, errHandoffNotFound
	}
	if sess.UserID != userID {
		return handoffSnapshot{}, errHandoffForbidden
	}
	if now.After(sess.ExpiresAt) {
		snap := sess.snapshot(now)
		m.deleteSessionLocked(sess)
		return snap, nil
	}
	return sess.snapshot(now), nil
}

func (m *handoffStore) GetImageForUser(id, userID string) ([]byte, string, error) {
	now := m.nowFunc().UTC()

	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.byID[id]
	if !ok {
		return nil, "", errHandoffNotFound
	}
	if sess.UserID != userID {
		return nil, "", errHandoffForbidden
	}
	if now.After(sess.ExpiresAt) {
		m.deleteSessionLocked(sess)
		return nil, "", errHandoffExpired
	}
	if len(sess.ImageData) == 0 {
		return nil, "", errHandoffNoImage
	}
	return sess.ImageData, sess.ContentType, nil
}

func (m *handoffStore) CancelForUser(id, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.byID[id]
	if !ok {
		return errHandoffNotFound
	}
	if sess.UserID != userID {
		return errHandoffForbidden
	}
	m.deleteSessionLocked(sess)
	return nil
}

func (m *handoffStore) TouchPublic(token string) (string, time.Time, int, error) {
	now := m.nowFunc().UTC()
	hash := hashHandoffToken(token)

	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.byTokenHash[hash]
	if !ok {
		return "", time.Time{}, 0, errHandoffNotFound
	}
	if now.After(sess.ExpiresAt) {
		m.deleteSessionLocked(sess)
		return "", time.Time{}, 0, errHandoffExpired
	}
	if sess.Status == handoffStatusWaiting {
		sess.Status = handoffStatusConnected
	}
	ttl := int(sess.ExpiresAt.Sub(now).Seconds())
	if ttl < 0 {
		ttl = 0
	}
	return sess.Status, sess.ExpiresAt, ttl, nil
}

func (m *handoffStore) ValidatePublicForUpload(token string) error {
	now := m.nowFunc().UTC()
	hash := hashHandoffToken(token)

	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.byTokenHash[hash]
	if !ok {
		return errHandoffNotFound
	}
	if now.After(sess.ExpiresAt) {
		m.deleteSessionLocked(sess)
		return errHandoffExpired
	}
	if sess.Status == handoffStatusUploaded {
		return errHandoffAlreadyUsed
	}
	return nil
}

func (m *handoffStore) StorePublicUpload(token string, imageData []byte, contentType string) (time.Time, int, error) {
	now := m.nowFunc().UTC()
	hash := hashHandoffToken(token)

	m.mu.Lock()
	defer m.mu.Unlock()

	m.gcLocked(now)

	sess, ok := m.byTokenHash[hash]
	if !ok {
		return time.Time{}, 0, errHandoffNotFound
	}
	if now.After(sess.ExpiresAt) {
		m.deleteSessionLocked(sess)
		return time.Time{}, 0, errHandoffExpired
	}
	if sess.Status == handoffStatusUploaded {
		return time.Time{}, 0, errHandoffAlreadyUsed
	}
	if m.bufferedBytesLocked()+int64(len(imageData)) > handoffMaxTotalImageBytes {
		return time.Time{}, 0, errHandoffBufferFull
	}

	sess.ImageData = imageData
	sess.ContentType = contentType
	sess.Status = handoffStatusUploaded

	ttl := int(sess.ExpiresAt.Sub(now).Seconds())
	if ttl < 0 {
		ttl = 0
	}
	return sess.ExpiresAt, ttl, nil
}

func (h *ItemizedHandlers) registerHandoffRoutes(mux *http.ServeMux) {
	// Desktop-controlled mailbox routes (session-only + CSRF + owner verified).
	mux.HandleFunc("POST /api/v1/receipt-handoffs", RequireAuth(auth.ScopeWriteExpenses, RequireSession(h.CreateReceiptHandoff)))
	mux.HandleFunc("GET /api/v1/receipt-handoffs/{id}", RequireAuth(auth.ScopeWriteExpenses, RequireSession(h.GetReceiptHandoff)))
	mux.HandleFunc("GET /api/v1/receipt-handoffs/{id}/image", RequireAuth(auth.ScopeWriteExpenses, RequireSession(h.GetReceiptHandoffImage)))
	mux.HandleFunc("DELETE /api/v1/receipt-handoffs/{id}", RequireAuth(auth.ScopeWriteExpenses, RequireSession(h.CancelReceiptHandoff)))

	// Public phone-capture routes (scoped strictly to the single-use unguessable token; zero PII).
	mux.HandleFunc("GET /api/v1/scan-handoff/{token}", h.GetPublicScanHandoff)
	mux.HandleFunc("POST /api/v1/scan-handoff/{token}/upload", h.UploadPublicScanHandoff)
}

type createHandoffResponse struct {
	ID          string `json:"id"`
	HandoffPath string `json:"handoff_path"`
	HandoffURL  string `json:"handoff_url"`
	Status      string `json:"status"`
	ExpiresAt   string `json:"expires_at"`
	TTLSeconds  int    `json:"ttl_seconds"`
}

func (h *ItemizedHandlers) buildHandoffURL(r *http.Request, handoffPath string) string {
	base := strings.TrimRight(strings.TrimSpace(h.cfg.BaseURL), "/")
	if base != "" {
		return base + handoffPath
	}
	if r != nil && strings.TrimSpace(r.Host) != "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(firstForwardedProto(r.Header.Get("X-Forwarded-Proto")), "https") {
			scheme = "https"
		}
		return scheme + "://" + strings.TrimSpace(r.Host) + handoffPath
	}
	return handoffPath
}

// CreateReceiptHandoff handles POST /api/v1/receipt-handoffs.
func (h *ItemizedHandlers) CreateReceiptHandoff(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())

	id, rawToken, snap, err := h.handoffs.Create(p.User.ID)
	if err != nil {
		if errors.Is(err, errHandoffCapacityFull) {
			WriteError(w, http.StatusServiceUnavailable, "HANDOFF_CAPACITY", "Too many active phone handoff sessions — please try again shortly", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to create phone handoff session", nil)
		return
	}

	handoffPath := "/scan/" + rawToken
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusCreated, createHandoffResponse{
		ID:          id,
		HandoffPath: handoffPath,
		HandoffURL:  h.buildHandoffURL(r, handoffPath),
		Status:      snap.Status,
		ExpiresAt:   snap.ExpiresAt,
		TTLSeconds:  snap.TTLSeconds,
	})
}

// GetReceiptHandoff handles GET /api/v1/receipt-handoffs/{id}.
func (h *ItemizedHandlers) GetReceiptHandoff(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	id := strings.TrimSpace(r.PathValue("id"))

	snap, err := h.handoffs.GetForUser(id, p.User.ID)
	if err != nil {
		writeHandoffLookupError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, snap)
}

// GetReceiptHandoffImage handles GET /api/v1/receipt-handoffs/{id}/image.
func (h *ItemizedHandlers) GetReceiptHandoffImage(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	id := strings.TrimSpace(r.PathValue("id"))

	imageBytes, contentType, err := h.handoffs.GetImageForUser(id, p.User.ID)
	if err != nil {
		if errors.Is(err, errHandoffNoImage) {
			WriteError(w, http.StatusNotFound, "HANDOFF_NO_IMAGE", "No photo has been uploaded for this handoff yet", nil)
			return
		}
		writeHandoffLookupError(w, err)
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(imageBytes)
}

// CancelReceiptHandoff handles DELETE /api/v1/receipt-handoffs/{id}.
func (h *ItemizedHandlers) CancelReceiptHandoff(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	id := strings.TrimSpace(r.PathValue("id"))

	if err := h.handoffs.CancelForUser(id, p.User.ID); err != nil {
		if errors.Is(err, errHandoffNotFound) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeHandoffLookupError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetPublicScanHandoff handles GET /api/v1/scan-handoff/{token}.
func (h *ItemizedHandlers) GetPublicScanHandoff(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	if token == "" {
		WriteError(w, http.StatusNotFound, "HANDOFF_NOT_FOUND", "This scan link is invalid or has been cancelled", nil)
		return
	}

	status, expiresAt, ttlSeconds, err := h.handoffs.TouchPublic(token)
	if err != nil {
		writeHandoffLookupError(w, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"status":      status,
		"expires_at":  expiresAt.UTC().Format(time.RFC3339),
		"ttl_seconds": ttlSeconds,
	})
}

// UploadPublicScanHandoff handles POST /api/v1/scan-handoff/{token}/upload.
func (h *ItemizedHandlers) UploadPublicScanHandoff(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	if token == "" {
		WriteError(w, http.StatusNotFound, "HANDOFF_NOT_FOUND", "This scan link is invalid or has been cancelled", nil)
		return
	}

	// Validate token before reading the upload body so invalid/expired/used links fail fast.
	if err := h.handoffs.ValidatePublicForUpload(token); err != nil {
		writeHandoffLookupError(w, err)
		return
	}

	maxUploadBytes := h.receiptSvc.MaxUploadBytes()
	imageBytes, ok := readUploadedImage(w, r, maxUploadBytes)
	if !ok {
		return
	}

	contentType, err := receipt.ValidateImage(imageBytes, maxUploadBytes)
	if err != nil {
		h.writeReceiptScanError(w, err, maxUploadBytes)
		return
	}

	expiresAt, ttlSeconds, err := h.handoffs.StorePublicUpload(token, imageBytes, contentType)
	if err != nil {
		if errors.Is(err, errHandoffBufferFull) {
			WriteError(w, http.StatusServiceUnavailable, "HANDOFF_CAPACITY", "Server is busy receiving receipt photos — please try again shortly", nil)
			return
		}
		writeHandoffLookupError(w, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"status":       handoffStatusUploaded,
		"byte_size":    len(imageBytes),
		"content_type": contentType,
		"expires_at":   expiresAt.UTC().Format(time.RFC3339),
		"ttl_seconds":  ttlSeconds,
	})
}

func writeHandoffLookupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errHandoffForbidden):
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "You do not have access to this handoff session", nil)
	case errors.Is(err, errHandoffExpired):
		WriteError(w, http.StatusGone, "HANDOFF_EXPIRED", "This scan link has expired — generate a new one on your computer", nil)
	case errors.Is(err, errHandoffAlreadyUsed):
		WriteError(w, http.StatusConflict, "HANDOFF_ALREADY_USED", "A photo has already been sent for this scan link", nil)
	default:
		WriteError(w, http.StatusNotFound, "HANDOFF_NOT_FOUND", "This scan link is invalid or has been cancelled", nil)
	}
}
