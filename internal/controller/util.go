package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// iso formats seconds since the epoch as the controller writes times: RFC 3339 in UTC, whole seconds.
func iso(t float64) string {
	return time.Unix(int64(math.Floor(t)), 0).UTC().Format("2006-01-02T15:04:05Z")
}

// parseISO is the inverse of iso: seconds since the epoch, 0 for a missing or unreadable time.
// Only the exact form iso writes (and GitHub uses) is read.
func parseISO(text string) float64 {
	t, err := time.Parse("2006-01-02T15:04:05Z", text)
	if err != nil {
		return 0
	}
	return float64(t.Unix())
}

// wallClock is seconds since the epoch, with fractions.
func wallClock() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

// truncate cuts a string to at most n characters (code points, not bytes).
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// truncateBytes cuts raw bytes to at most n and replaces invalid UTF-8 with U+FFFD.
func truncateBytes(raw []byte, n int) string {
	if len(raw) > n {
		raw = raw[:n]
	}
	return strings.ToValidUTF8(string(raw), "�")
}

var spaces = regexp.MustCompile(`\s+`)

// oneLine collapses every run of whitespace to one space and trims the ends.
func oneLine(s string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

// escapeFilePath escapes each segment of a slash-separated file path for a URL path, keeping
// the slashes.
func escapeFilePath(p string) string {
	segments := strings.Split(p, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// response is one HTTP answer: an error status is returned as data, not as an error.
type response struct {
	Status int
	Header http.Header
	Body   []byte
}

// doHTTP makes one request. body may be nil, []byte (sent as is) or anything JSON can encode
// (sent as JSON, with Content-Type application/json unless a header sets it). Only a failure to
// get any answer is an error, and that one is transient.
func doHTTP(parent context.Context, client *http.Client, method, url string, body any, headers map[string]string, timeout time.Duration) (response, error) {
	var reader io.Reader
	contentType := ""
	switch b := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			return response{}, err
		}
		reader = bytes.NewReader(raw)
		contentType = "application/json"
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return response{}, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if contentType != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		return response{}, transientError{err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return response{}, transientError{err}
	}
	return response{Status: resp.StatusCode, Header: resp.Header, Body: raw}, nil
}

// message is the "message" key of a JSON object answer, "" otherwise.
func message(raw []byte) string {
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	if m, ok := obj["message"]; ok && m != nil {
		return fmt.Sprint(m)
	}
	return ""
}
