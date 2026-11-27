package cartesia

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// maxErrorBody bounds the error body read from a failed response: Cartesia's
// error object is a few hundred bytes.
const maxErrorBody = 64 << 10

// ErrErrorBodyTooLarge is the cause of an [*APIError] whose response body was
// larger than the SDK reads; the error then carries no parsed fields.
var ErrErrorBodyTooLarge = errors.New("cartesia: error body too large")

// APIError represents an error returned by the Cartesia API: an HTTP response
// with an error status, or a refused WebSocket upgrade. The error object
// Cartesia sends (error_code, title, message, request_id, doc_url) is parsed
// into its fields; Body keeps the bytes read. Err is the reason the body could
// not be read or parsed, nil when it was.
type APIError struct {
	StatusCode int
	// ErrorCode is Cartesia's machine-readable code, empty when it sent null.
	ErrorCode string
	Title     string
	Message   string
	RequestID string
	DocURL    string
	Body      []byte
	Header    http.Header
	Err       error
}

// apiErrorObject is the error object Cartesia sends from API version
// 2026-03-01 on, in the shape of its HTTP error responses.
type apiErrorObject struct {
	ErrorCode *string `json:"error_code"`
	Title     string  `json:"title"`
	Message   string  `json:"message"`
	RequestID string  `json:"request_id"`
	DocURL    string  `json:"doc_url"`
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "cartesia: %d", e.StatusCode)
	if e.ErrorCode != "" {
		b.WriteString(" " + e.ErrorCode)
	}
	if e.Title != "" {
		b.WriteString(": " + e.Title)
	}
	if e.Message != "" {
		b.WriteString(": " + e.Message)
	}
	if e.Err != nil {
		b.WriteString(": " + e.Err.Error())
	}
	return b.String()
}

// Unwrap returns the reason the error body could not be read or parsed.
func (e *APIError) Unwrap() error {
	return e.Err
}

// ConnectionError represents a network-level connection failure.
type ConnectionError struct {
	Err error
}

func (e *ConnectionError) Error() string {
	return fmt.Sprintf("cartesia: connection error: %s", e.Err)
}

func (e *ConnectionError) Unwrap() error {
	return e.Err
}

// TimeoutError represents a request timeout.
type TimeoutError struct {
	Err error
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("cartesia: timeout: %s", e.Err)
}

func (e *TimeoutError) Unwrap() error {
	return e.Err
}

// newAPIError reads at most maxErrorBody bytes of the response body, closes
// it, and builds the APIError from the error object it carries. A body that
// cannot be read, is larger than maxErrorBody or is not an error object sets
// Err and leaves the parsed fields empty.
func newAPIError(resp *http.Response) *APIError {
	apiErr := &APIError{StatusCode: resp.StatusCode, Header: resp.Header}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody+1))
	closeErr := resp.Body.Close()
	switch {
	case err != nil:
		apiErr.Err = fmt.Errorf("cartesia: read error body: %w", err)
		return apiErr
	case len(body) > maxErrorBody:
		apiErr.Err = ErrErrorBodyTooLarge
		return apiErr
	case closeErr != nil:
		apiErr.Err = fmt.Errorf("cartesia: close error body: %w", closeErr)
	}
	apiErr.Body = body
	var obj apiErrorObject
	if err := json.Unmarshal(body, &obj); err != nil {
		apiErr.Err = errors.Join(apiErr.Err, fmt.Errorf("cartesia: decode error body: %w", err))
		return apiErr
	}
	if obj.ErrorCode != nil {
		apiErr.ErrorCode = *obj.ErrorCode
	}
	apiErr.Title, apiErr.Message, apiErr.RequestID, apiErr.DocURL = obj.Title, obj.Message, obj.RequestID, obj.DocURL
	return apiErr
}

// Error classification helpers.

// IsNotFound reports whether err is a 404 Not Found API error.
func IsNotFound(err error) bool { return hasStatusCode(err, 404) }

// IsBadRequest reports whether err is a 400 Bad Request API error.
func IsBadRequest(err error) bool { return hasStatusCode(err, 400) }

// IsUnauthorized reports whether err is a 401 Unauthorized API error.
func IsUnauthorized(err error) bool { return hasStatusCode(err, 401) }

// IsForbidden reports whether err is a 403 Forbidden API error.
func IsForbidden(err error) bool { return hasStatusCode(err, 403) }

// IsConflict reports whether err is a 409 Conflict API error.
func IsConflict(err error) bool { return hasStatusCode(err, 409) }

// IsUnprocessableEntity reports whether err is a 422 Unprocessable Entity API error.
func IsUnprocessableEntity(err error) bool { return hasStatusCode(err, 422) }

// IsRateLimited reports whether err is a 429 Rate Limited API error.
func IsRateLimited(err error) bool { return hasStatusCode(err, 429) }

// IsServerError reports whether err is a 5xx server error.
func IsServerError(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode >= 500
	}
	return false
}

// IsConnectionError reports whether err is a connection-level error.
func IsConnectionError(err error) bool {
	var connErr *ConnectionError
	return errors.As(err, &connErr)
}

// IsTimeoutError reports whether err is a timeout error.
func IsTimeoutError(err error) bool {
	var timeoutErr *TimeoutError
	return errors.As(err, &timeoutErr)
}

func hasStatusCode(err error, code int) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == code
	}
	return false
}
