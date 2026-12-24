package server

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/policy"
	wp "github.com/paurosello/kfactory/internal/writepath"
)

// submitSH is the helper the author runs in its sandbox, served at GET /author/submit.sh.
//
//go:embed submit.sh
var submitSH []byte

// Handler serves /mcp, POST /author/change and GET /author/submit.sh. Other paths answer 404 and
// other methods 405, with plain-text bodies ("Not Found", "Method Not Allowed").
func (s *Server) Handler() http.Handler {
	mcpHandler := s.mcpHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			mcpHandler.ServeHTTP(w, r)
		case "/author/change":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, "POST")
				return
			}
			s.authorChange(w, r)
		case "/author/submit.sh":
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				methodNotAllowed(w, "GET, HEAD")
				return
			}
			w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
			w.Header().Set("Content-Length", strconv.Itoa(len(submitSH)))
			if r.Method == http.MethodGet {
				w.Write(submitSH)
			}
		default:
			plain(w, http.StatusNotFound, "Not Found")
		}
	})
}

func plain(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(text)))
	w.WriteHeader(status)
	io.WriteString(w, text)
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	plain(w, http.StatusMethodNotAllowed, "Method Not Allowed")
}

// authorChange is the write path. busybox wget cuts a posted file at its first zero byte and
// shows no body on an error status, so the helper sends the tar as base64 text and asks for the
// status in the body instead. A conflict answer then also carries the conflicting files' content
// in a line section the helper reads with sh tools only (writepath.StatusInBody).
func (s *Server) authorChange(w http.ResponseWriter, r *http.Request) {
	inBody := r.Header.Get("X-Kfactory-Status-In-Body") == "1"
	reply := func(status int, answer wp.Obj) {
		if !inBody {
			text := wp.Compact(answer)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(len(text)))
			w.WriteHeader(status)
			io.WriteString(w, text)
			return
		}
		plain(w, http.StatusOK, wp.StatusInBody(status, answer))
	}
	errAnswer := func(status int, msg string) { reply(status, wp.Obj{{"error", msg}}) }

	// A write must see the round the controller wrote for this turn: list again (at most once a second).
	var c *caller
	err := s.refresh(time.Second)
	if err == nil {
		c, err = s.identify(r.Header, "change")
	}
	if err != nil {
		var denied *deniedError
		if errors.As(err, &denied) {
			errAnswer(403, err.Error())
		} else { // the definition not loaded, or the session table unreadable
			errAnswer(503, err.Error())
		}
		return
	}
	ctype, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	if strings.ToLower(strings.TrimSpace(ctype)) != "application/x-tar" {
		errAnswer(415, "send the change as Content-Type application/x-tar")
		return
	}
	tooLarge := "the archive is larger than " + strconv.Itoa(s.maxTarBytes) + " bytes"
	if declared := r.Header.Get("Content-Length"); declared != "" && isDigits(declared) {
		if n, err := strconv.ParseInt(declared, 10, 64); err != nil || n > int64(s.maxTarBytes) {
			errAnswer(413, tooLarge)
			return
		}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(s.maxTarBytes)+1))
	if err != nil {
		errAnswer(400, "the body could not be read")
		return
	}
	if len(body) > s.maxTarBytes {
		errAnswer(413, tooLarge)
		return
	}
	if strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Transfer-Encoding"))) == "base64" {
		decoded, err := base64.StdEncoding.DecodeString(string(bytes.Join(bytes.Fields(body), nil)))
		if err != nil {
			errAnswer(400, "the body is not valid base64")
			return
		}
		body = decoded
	}
	status, answer, internal := s.submit(c, body)
	if internal {
		// A GitHub answer without a field the write path indexes.
		plain(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	reply(status, answer)
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

func (s *Server) submit(c *caller, body []byte) (int, wp.Obj, bool) {
	if c.e.Resolution != nil {
		return 409, wp.Obj{{"error", "use resolve_base or decline for this round"}}, false
	}
	fail := func(err error) (int, wp.Obj, bool) {
		var we *wp.WriteError
		var re *runtimeError
		switch {
		case errors.As(err, &we):
			s.log.info("change refused sub=%s repo=%s issue=%d status=%d files=%d reason=%s", c.sub, c.e.Repo, c.e.Issue, we.Status,
				len(we.Files), wp.Runes(we.Message, 200))
			return we.Status, we.Answer(), false
		case errors.As(err, &re):
			s.log.info("change failed sub=%s repo=%s issue=%d error=%s", c.sub, c.e.Repo, c.e.Issue, wp.Runes(err.Error(), 200))
			return 502, wp.Obj{{"error", err.Error()}}, false
		}
		s.log.warning("change failed sub=%s repo=%s issue=%d error=%s", c.sub, c.e.Repo, c.e.Issue, wp.Runes(err.Error(), 200))
		return 500, nil, true
	}
	base, err := s.baseBranch(c)
	if err != nil {
		return fail(err)
	}
	// The definition's protected paths always hold .kfactory/**: loading the definition adds it.
	protected := append([]string{}, c.d.ProtectedPaths...)
	lim := s.writeLimits
	lim.Forbidden = forbidden
	lim.IsProtected = func(p string) bool {
		for _, pat := range protected {
			if policy.MatchPath(pat, p) {
				return true
			}
		}
		return false
	}
	result, err := wp.Apply(s.writeGitHub(c.token), c.e.Repo, c.e.Issue, branchOf(c.e.Issue), base, c.e.Round, body, lim)
	if err != nil {
		return fail(err)
	}
	get := func(k string) any { v, _ := result.Get(k); return v }
	pr, _ := get("pull_request").(wp.Obj)
	prNumber, _ := pr.Get("number")
	protectedOut, _ := get("protected").([]string)
	s.log.info("change sub=%s repo=%s issue=%d round=%s commit=%s changed=%s pr=%s protected=%d", c.sub, c.e.Repo, c.e.Issue,
		asText(get("round")), asText(get("commit")), asText(get("changed")), asText(prNumber), len(protectedOut))
	if note := asText(get("note")); get("note") != nil {
		s.log.info("change sub=%s repo=%s issue=%d note=%s", c.sub, c.e.Repo, c.e.Issue, note)
	}
	return 200, result, false
}
