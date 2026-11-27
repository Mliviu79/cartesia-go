package cartesia_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	cartesia "github.com/Mliviu79/cartesia-go"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"
)

func TestNewClient_RefusesAnEmptyVersion(t *testing.T) {
	c, err := cartesia.NewClient("test-key", "")
	if !errors.Is(err, cartesia.ErrVersionRequired) || c != nil {
		t.Fatalf("NewClient(no version) = %v, %v, want nil, ErrVersionRequired", c, err)
	}
}

func TestNewClient_Defaults(t *testing.T) {
	c := mustNewClient(t, "test-key")

	// Verify services are initialized.
	if c.TTS == nil {
		t.Error("expected TTS service to be initialized")
	}
	if c.Voices == nil {
		t.Error("expected Voices service to be initialized")
	}
	if c.Agents == nil {
		t.Error("expected Agents service to be initialized")
	}
	if c.Datasets == nil {
		t.Error("expected Datasets service to be initialized")
	}
	if c.STT == nil {
		t.Error("expected STT service to be initialized")
	}

	// We can verify defaults by making a request and inspecting headers.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify the version header carries the version the client was given.
		if got := r.Header.Get("Cartesia-Version"); got != string(testVersion) {
			t.Errorf("expected Cartesia-Version %q, got %q", testVersion, got)
		}
		// Verify auth header uses apiKey.
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("expected Authorization 'Bearer test-key', got %q", got)
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(cartesia.GetStatusResponse{OK: true, Version: "1.0"})
	}))
	defer ts.Close()

	c2 := mustNewClient(t, "test-key", cartesia.WithBaseURL(ts.URL))
	_, err := c2.GetStatus(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestNewClient_WithOptions(t *testing.T) {
	logger, _ := zap.NewDevelopment()
	tracer := noop.NewTracerProvider().Tracer("test")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify token takes precedence.
		if got := r.Header.Get("Authorization"); got != "Bearer my-token" {
			t.Errorf("expected Authorization 'Bearer my-token', got %q", got)
		}
		// Verify the version given to NewClient.
		if got := r.Header.Get("Cartesia-Version"); got != "2026-03-01" {
			t.Errorf("expected Cartesia-Version '2026-03-01', got %q", got)
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(cartesia.GetStatusResponse{OK: true, Version: "1.0"})
	}))
	defer ts.Close()

	c, err := cartesia.NewClient("api-key", "2026-03-01",
		cartesia.WithBaseURL(ts.URL),
		cartesia.WithMaxRetries(5),
		cartesia.WithToken("my-token"),
		cartesia.WithLogger(logger),
		cartesia.WithTracer(tracer),
	)
	if err != nil {
		t.Fatalf("NewClient() = %v, want nil", err)
	}

	resp, err := c.GetStatus(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.OK {
		t.Error("expected OK to be true")
	}
	if resp.Version != "1.0" {
		t.Errorf("expected Version '1.0', got %q", resp.Version)
	}
}

func TestGetStatus_ParsesResponse(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("expected GET, got %s", r.Method)
		}
		if r.URL.Path != "/" {
			t.Errorf("expected path '/', got %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":      true,
			"version": "2.5.0",
		})
	}))
	defer ts.Close()

	c := mustNewClient(t, "key", cartesia.WithBaseURL(ts.URL), cartesia.WithMaxRetries(0))
	resp, err := c.GetStatus(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.OK {
		t.Error("expected OK=true")
	}
	if resp.Version != "2.5.0" {
		t.Errorf("expected version '2.5.0', got %q", resp.Version)
	}
}

func TestGetStatus_APIError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error_code":null,"title":"Forbidden","message":"access denied","request_id":"req-1","doc_url":"https://docs.cartesia.ai/x"}`))
	}))
	defer ts.Close()

	c := mustNewClient(t, "bad-key", cartesia.WithBaseURL(ts.URL), cartesia.WithMaxRetries(0))
	_, err := c.GetStatus(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}

	var apiErr *cartesia.APIError
	if !cartesia.IsForbidden(err) {
		t.Error("expected IsForbidden to be true")
	}

	// Use errors.As pattern.
	if ok := isAPIError(err, &apiErr); !ok {
		t.Fatal("expected *APIError")
	}
	if apiErr.StatusCode != 403 {
		t.Errorf("expected status 403, got %d", apiErr.StatusCode)
	}
	if apiErr.Message != "access denied" || apiErr.Title != "Forbidden" || apiErr.RequestID != "req-1" || apiErr.DocURL != "https://docs.cartesia.ai/x" || apiErr.ErrorCode != "" || apiErr.Err != nil {
		t.Errorf("APIError = %+v, want the parsed error object with no ErrorCode and no Err", apiErr)
	}
}

// TestGetStatus_APIErrorBodyNotAnErrorObject verifies a body that is not
// Cartesia's error object is kept in Body and its decode failure is the
// APIError's Err, not a silent empty message.
func TestGetStatus_APIErrorBodyNotAnErrorObject(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream down"))
	}))
	defer ts.Close()

	c := mustNewClient(t, "key", cartesia.WithBaseURL(ts.URL), cartesia.WithMaxRetries(0))
	_, err := c.GetStatus(context.Background())
	var apiErr *cartesia.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("GetStatus() = %v, want an *APIError", err)
	}
	if apiErr.StatusCode != http.StatusBadGateway || string(apiErr.Body) != "upstream down" || apiErr.Err == nil || apiErr.Message != "" {
		t.Errorf("APIError = %+v, want status 502, the raw body and a decode Err", apiErr)
	}
}

// TestGetStatus_APIErrorBodyTooLarge verifies an error body past the read
// bound is refused with ErrErrorBodyTooLarge, never parsed truncated.
func TestGetStatus_APIErrorBodyTooLarge(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write(bytes.Repeat([]byte("a"), 64<<10+1))
	}))
	defer ts.Close()

	c := mustNewClient(t, "key", cartesia.WithBaseURL(ts.URL), cartesia.WithMaxRetries(0))
	_, err := c.GetStatus(context.Background())
	if !errors.Is(err, cartesia.ErrErrorBodyTooLarge) || !cartesia.IsBadRequest(err) {
		t.Fatalf("GetStatus() = %v, want a 400 APIError matching ErrErrorBodyTooLarge", err)
	}
}

// isAPIError is a test helper that uses errors.As.
func isAPIError(err error, target **cartesia.APIError) bool {
	return err != nil && func() bool {
		var ae *cartesia.APIError
		ok := false
		// Use a type switch for simplicity.
		for e := err; e != nil; {
			if a, ok2 := e.(*cartesia.APIError); ok2 {
				*target = a
				return true
			}
			if u, ok2 := e.(interface{ Unwrap() error }); ok2 {
				e = u.Unwrap()
			} else {
				break
			}
		}
		_ = ae
		_ = ok
		return false
	}()
}
