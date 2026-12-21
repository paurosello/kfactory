package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestTransientErrors(t *testing.T) {
	agents := schema.GroupResource{Group: "api.kagent.dev", Resource: "agents"}
	gh := func(status int, header, body string) error {
		h := http.Header{}
		if header != "" {
			h.Set(header, "0")
		}
		return ghError("GET", "/x", response{Status: status, Header: h, Body: []byte(body)})
	}
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"github 502":             {gh(502, "", ""), true},
		"github 429":             {gh(429, "", ""), true},
		"github primary limit":   {gh(403, "X-RateLimit-Remaining", ""), true},
		"github retry-after":     {gh(403, "Retry-After", ""), true},
		"github secondary limit": {gh(403, "", `{"message":"You have exceeded a secondary rate limit."}`), true},
		"github no permission":   {gh(403, "", `{"message":"Resource not accessible by integration"}`), false},
		"github 401":             {gh(401, "", ""), false},
		"github 404":             {gh(404, "", ""), false},
		"github 422":             {gh(422, "", ""), false},
		"wrapped":                {fmt.Errorf("author App: %w", gh(503, "", "")), true},
		"kube 500":               {kubeError("x", apierrors.NewInternalError(errors.New("etcd"))), true},
		"kube 503":               {kubeError("x", apierrors.NewServiceUnavailable("down")), true},
		"kube 429":               {kubeError("x", apierrors.NewTooManyRequestsError("slow down")), true},
		"kube 404":               {kubeError("x", apierrors.NewNotFound(agents, "a")), false},
		"kube 403":               {kubeError("x", apierrors.NewForbidden(agents, "a", errors.New("rbac"))), false},
		"kube no answer":         {kubeError("x", context.DeadlineExceeded), true},
		"turn active":            {&ErrTurnActive{"busy"}, true},
		"other":                  {errors.New("connection refused"), false},
	} {
		if got := isTransient(c.err); got != c.want {
			t.Errorf("%s: %v, want %v (%v)", name, got, c.want, c.err)
		}
	}

	// The same through kagent's two bindings, and with nobody listening.
	var status int
	var header, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if header != "" {
			w.Header().Set("grpc-status", header)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	k := &Kagent{URL: srv.URL, Namespace: "kf", TokenFile: tokenFile(t), Client: srv.Client()}
	for _, c := range []struct {
		status   int
		body     string
		want, ok bool
	}{
		{503, "upstream connect error", true, false},
		{503, `{"message":"no healthy upstream"}`, true, false},
		{429, `{"error":"slow down"}`, true, false},
		{200, `{"error":{"code":-32603,"message":"internal error"}}`, true, false},
		{200, `{"error":{"code":-32001,"message":"task not found"}}`, false, false},
		{404, `{"message":"no such agent"}`, false, false},
		{401, "", false, false},
		{200, `{"result":{"task":{"status":{"state":"TASK_STATE_WORKING"}}}}`, false, true},
	} {
		status, header, body = c.status, "", c.body
		_, _, err := k.Task("a", "t")
		if (err == nil) != c.ok || isTransient(err) != c.want {
			t.Errorf("GetTask %d %s: %v", c.status, c.body, err)
		}
	}
	for _, c := range []struct {
		status int
		code   string
		want   bool
	}{{502, "", true}, {404, "", false}, {200, "14", true}, {200, "4", true}, {200, "13", true}, {200, "5", false}, {200, "7", false}, {200, "12", false}} {
		status, header, body = c.status, c.code, ""
		if _, err := k.CreateSession("a", "r"); err == nil || isTransient(err) != c.want {
			t.Errorf("CreateSession %d, gRPC %q: %v", c.status, c.code, err)
		}
	}
	srv.Close()
	if _, _, err := k.Task("a", "t"); !isTransient(err) {
		t.Errorf("nobody listening: %v", err)
	}
}
