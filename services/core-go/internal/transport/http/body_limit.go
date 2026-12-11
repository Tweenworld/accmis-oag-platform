package httptransport

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// DefaultMaxJSONBodyBytes caps JSON request bodies at 1 MiB. Every ACCMIS JSON
// payload is small — a structured count-by-count reply is a few KiB — so the
// cap is generous for legitimate traffic while keeping a single request from
// buffering arbitrary memory. Binary evidence never travels as JSON; it uses
// the streaming base64/chunk endpoints, which this middleware does not touch.
const DefaultMaxJSONBodyBytes int64 = 1 << 20

// MaxJSONBodyBytesFromEnv reads MAX_JSON_BODY_BYTES, falling back to the
// default. A malformed or non-positive value is ignored so a typo cannot
// silently remove the cap.
func MaxJSONBodyBytesFromEnv() int64 {
	raw := strings.TrimSpace(os.Getenv("MAX_JSON_BODY_BYTES"))
	if raw == "" {
		return DefaultMaxJSONBodyBytes
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return DefaultMaxJSONBodyBytes
	}
	return n
}

func isJSONContentType(contentType string) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

// LimitJSONRequestBody caps JSON request bodies. Oversized bodies declare
// themselves with Content-Length and are rejected before any read; a chunked
// body with no (or a lying) Content-Length is still bounded by
// http.MaxBytesReader, which fails the read rather than growing the heap.
func LimitJSONRequestBody(maxBytes int64) func(http.Handler) http.Handler {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxJSONBodyBytes
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body == nil || r.Body == http.NoBody || !isJSONContentType(r.Header.Get("Content-Type")) {
				next.ServeHTTP(w, r)
				return
			}
			if r.ContentLength > maxBytes {
				writePayloadTooLarge(w, maxBytes)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			next.ServeHTTP(w, r)
		})
	}
}

func writePayloadTooLarge(w http.ResponseWriter, maxBytes int64) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusRequestEntityTooLarge)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  "Request Entity Too Large",
		"status": http.StatusRequestEntityTooLarge,
		"code":   "ERR_PAYLOAD_TOO_LARGE",
		"detail": "JSON request body exceeds the " + strconv.FormatInt(maxBytes, 10) + "-byte limit",
	})
}
