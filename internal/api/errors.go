package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// MaxJSONBodyBytes is the maximum allowed JSON request body size (1 MB).
const MaxJSONBodyBytes int64 = 1 << 20

// Sentinel errors returned by DecodeJSON.
var (
	ErrBodyTooLarge = errors.New("request body exceeds maximum allowed size of 1 MB")
	ErrEmptyBody    = errors.New("request body must not be empty")
	ErrInvalidJSON  = errors.New("invalid JSON request body")
)

// ErrorBody describes a structured API error inside an ErrorEnvelope.
type ErrorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// ErrorEnvelope is the canonical JSON error payload returned by all API endpoints.
type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

// WriteJSON serializes v as JSON and writes it with the given HTTP status code.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	if status == http.StatusNoContent || v == nil {
		w.WriteHeader(status)
		return
	}

	payload, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"INTERNAL_ERROR","message":"failed to encode response"}}`))
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

// WriteError writes a structured JSON error envelope:
// {"error":{"code":...,"message":...,"details":...}}.
func WriteError(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	env := ErrorEnvelope{
		Error: ErrorBody{
			Code:    code,
			Message: message,
			Details: details,
		},
	}
	WriteJSON(w, status, env)
}

// DecodeJSON reads and decodes a single JSON value from r.Body into dst,
// enforcing the 1 MB MaxJSONBodyBytes limit.
func DecodeJSON(r *http.Request, dst any) error {
	if r == nil || r.Body == nil {
		return ErrEmptyBody
	}
	defer r.Body.Close()

	limited := io.LimitReader(r.Body, MaxJSONBodyBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return fmt.Errorf("read request body: %w", err)
	}
	if int64(len(data)) > MaxJSONBodyBytes {
		return ErrBodyTooLarge
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return ErrEmptyBody
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}

	// Ensure there is no trailing unexpected data after the first JSON value.
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("%w: unexpected trailing data", ErrInvalidJSON)
	}
	return nil
}

// writeDecodeError writes the appropriate 400 or 413 API error response for DecodeJSON errors.
func writeDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrBodyTooLarge) {
		WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body exceeds 1 MB limit", nil)
		return
	}
	WriteError(w, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON", nil)
}
