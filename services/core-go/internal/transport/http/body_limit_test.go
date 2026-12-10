package httptransport

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLimitJSONRequestBodyRejectsOversizedDeclaredBody(t *testing.T) {
	called := false
	handler := LimitJSONRequestBody(16)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/advocate/cases/x/reply",
		strings.NewReader(`{"allegation_id":"0123456789abcdef"}`))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if called {
		t.Fatal("the downstream handler must not run for an oversized body")
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, "ERR_PAYLOAD_TOO_LARGE") {
		t.Fatalf("body = %q, want ERR_PAYLOAD_TOO_LARGE", body)
	}
}

func TestLimitJSONRequestBodyCapsUnknownLength(t *testing.T) {
	var readErr error
	handler := LimitJSONRequestBody(8)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/advocate/cases/x/reply",
		strings.NewReader(`{"narrative":"far longer than eight bytes"}`))
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = -1

	handler.ServeHTTP(httptest.NewRecorder(), req)

	if readErr == nil {
		t.Fatal("expected http.MaxBytesReader to fail the read for an unbounded chunked body")
	}
}

func TestLimitJSONRequestBodyLeavesOtherBodiesAlone(t *testing.T) {
	for _, tc := range []struct {
		name        string
		contentType string
	}{
		{name: "binary upload", contentType: "application/octet-stream"},
		{name: "multipart", contentType: "multipart/form-data; boundary=xyz"},
		{name: "no content type", contentType: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var read int
			handler := LimitJSONRequestBody(8)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatalf("non-JSON body must not be capped: %v", err)
				}
				read = len(body)
			}))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/seal",
				strings.NewReader(`{"payload_base64":"a much longer body than eight bytes"}`))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}

			handler.ServeHTTP(httptest.NewRecorder(), req)

			if read == 0 {
				t.Fatal("handler did not read the body")
			}
		})
	}
}

func TestMaxJSONBodyBytesFromEnvFallsBackOnGarbage(t *testing.T) {
	t.Setenv("MAX_JSON_BODY_BYTES", "")
	if got := MaxJSONBodyBytesFromEnv(); got != DefaultMaxJSONBodyBytes {
		t.Fatalf("empty value = %d, want default %d", got, DefaultMaxJSONBodyBytes)
	}
	t.Setenv("MAX_JSON_BODY_BYTES", "not-a-number")
	if got := MaxJSONBodyBytesFromEnv(); got != DefaultMaxJSONBodyBytes {
		t.Fatalf("garbage value = %d, want default %d", got, DefaultMaxJSONBodyBytes)
	}
	t.Setenv("MAX_JSON_BODY_BYTES", "0")
	if got := MaxJSONBodyBytesFromEnv(); got != DefaultMaxJSONBodyBytes {
		t.Fatalf("zero value = %d, want default %d", got, DefaultMaxJSONBodyBytes)
	}
	t.Setenv("MAX_JSON_BODY_BYTES", "2048")
	if got := MaxJSONBodyBytesFromEnv(); got != 2048 {
		t.Fatalf("valid value = %d, want 2048", got)
	}
}
