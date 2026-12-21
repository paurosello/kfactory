package server

import (
	"net/http"
	"strings"
)

// acceptBoth lets a POST to /mcp through the SDK's streamable handler when its Accept header does
// not list both application/json and text/event-stream, which the SDK requires even though this
// server always answers with JSON. Not every MCP client sends both.
func acceptBoth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			accept := strings.ToLower(strings.Join(r.Header.Values("Accept"), ","))
			if !strings.Contains(accept, "application/json") || !strings.Contains(accept, "text/event-stream") {
				r.Header.Set("Accept", "application/json, text/event-stream")
			}
		}
		next.ServeHTTP(w, r)
	})
}
