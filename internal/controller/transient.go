package controller

import (
	"errors"
	"net/http"
	"strings"
)

// Which failed calls say nothing about an Agent's turn: kagent, GitHub or Kubernetes could not be
// reached, or answered that it cannot serve the call now.

// transientError marks such a failure. The clients (doHTTP, ghError, kubeError, Kagent) set it
// where they still know the status; the words of the error stay as they are.
type transientError struct{ error }

func (e transientError) Unwrap() error { return e.error }

// transientIf marks err when yes holds.
func transientIf(yes bool, err error) error {
	if yes {
		return transientError{err}
	}
	return err
}

// isTransient says whether the same call may succeed later with nothing changed. kagent refusing
// a send while a turn runs on the session counts too: that turn ends.
func isTransient(err error) bool {
	var t transientError
	return errors.As(err, &t) || isTurnActive(err)
}

// transientStatus is an HTTP status of a server that cannot answer now, whatever the request.
func transientStatus(status int) bool {
	return status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout
}

// rateLimited is a 403 of GitHub's that is a rate limit, not a missing permission. A secondary
// limit may carry neither header; its message is then all that tells the two apart.
func rateLimited(resp response) bool {
	return resp.Status == http.StatusForbidden && (resp.Header.Get("Retry-After") != "" ||
		resp.Header.Get("X-RateLimit-Remaining") == "0" ||
		strings.Contains(strings.ToLower(message(resp.Body)), "rate limit"))
}

// transientGRPC are the gRPC status codes that stand for HTTP 429 and 5xx: UNKNOWN,
// DEADLINE_EXCEEDED, RESOURCE_EXHAUSTED, INTERNAL, UNAVAILABLE and DATA_LOSS. UNIMPLEMENTED (12)
// is left out: waiting does not add a method.
var transientGRPC = map[string]bool{"2": true, "4": true, "8": true, "13": true, "14": true, "15": true}

// rpcInternal is JSON-RPC's "Internal error", its counterpart of an HTTP 500.
const rpcInternal = "-32603"
