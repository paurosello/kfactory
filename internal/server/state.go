package server

import (
	"slices"

	"github.com/paurosello/kfactory/internal/definition"

	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	wp "github.com/paurosello/kfactory/internal/writepath"
)

// The session table: the kfactory Agents of the namespace are listed every
// KFACTORY_AGENT_RESYNC_SECONDS, and at once (at most once a second) for an unknown session, a
// missing definition, a write or a decline. The ConfigMap kfactory-definition (one key per watched
// repository) is read just before each list. The server keeps no other state, so any number of replicas can run.

const (
	lName          = "app.kubernetes.io/name"
	lRole          = "kfactory.dev/role"
	lKind          = "kfactory.dev/kind"
	lSession       = "kfactory.dev/session-id"
	lHead          = "kfactory.dev/head"
	aIssue         = "kfactory.dev/issue-ref"
	aPR            = "kfactory.dev/pull-request"
	aBase          = "kfactory.dev/merge-base"
	aRound         = "kfactory.dev/round"
	aTurnFor       = "kfactory.dev/turn-for"
	aQueued        = "kfactory.dev/turn-queued"
	aFeature       = "kfactory.dev/feature"
	aFeatureBranch = "kfactory.dev/base" // a sub-issue's feature branch, which its change goes into
)

var (
	roleNameRE = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`) // as the definition accepts
	refRE      = regexp.MustCompile(`^([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#([0-9]+)$`)
	roundRE    = regexp.MustCompile(`^[1-9][0-9]{0,3}$`)
	sha40RE    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	subjectRE  = regexp.MustCompile(`^actor/([^/]+)/session-([A-Za-z0-9][A-Za-z0-9._-]{0,62})$`)
	featureRE  = regexp.MustCompile(`^kfactory/issue-([1-9][0-9]{0,9})$`)
	roleKinds  = map[string]bool{"gate": true, "author": true, "router": true, "reviewer": true}
)

// entry is one served session. Kind is "" for an Agent without a known kind: it is kept, so the
// caller is told why it is denied instead of being called unknown.
type entry struct {
	Agent, Role, Kind, Repo string
	Issue                   int
	PR                      int // 0: none
	Head, MergeBase         string
	Round                   *int
	Resolution              *wp.BaseMerge
	// Parent is the parent of a sub-issue (0: none), whose branch is the base of this issue's change.
	Parent int
	// Feature: the issue is a parent whose change was put together from its sub-issues.
	Feature bool
	// EditedAt is when the current turn was queued, for a gate turn that answers an edit of the
	// issue; zero for any other turn.
	EditedAt time.Time
}

func ref(value string) (string, int, bool) {
	m := refRE.FindStringSubmatch(value)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	return m[1], n, true
}

func strMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

// sessionOf is the session id and entry of a kfactory Agent that has a session and is complete
// for its kind. Every kind needs the issue; router and reviewer need the pull request and the
// head; a reviewer needs the merge base too (the router has no workspace).
func (s *Server) sessionOf(agent map[string]any) (string, *entry, bool) {
	md := strMap(agent["metadata"])
	labels, notes := strMap(md["labels"]), strMap(md["annotations"])
	sid, role, kind := wp.Str(labels[lSession]), wp.Str(labels[lRole]), wp.Str(labels[lKind])
	if labels[lName] != "kfactory" || sid == "" || !roleNameRE.MatchString(role) {
		return "", nil, false
	}
	if !roleKinds[kind] {
		kind = ""
	}
	repo, issue, found := ref(wp.Str(notes[aIssue]))
	if !found || !slices.Contains(s.cfg.Repos, repo) {
		return "", nil, false
	}
	e := &entry{Agent: wp.Str(md["name"]), Role: role, Kind: kind, Repo: repo, Issue: issue, Feature: notes[aFeature] == "true"}
	if m := featureRE.FindStringSubmatch(wp.Str(notes[aFeatureBranch])); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n != issue {
			e.Parent = n
		}
	}
	if kind == "gate" && strings.HasPrefix(wp.Str(notes[aTurnFor]), "edit-") {
		e.EditedAt, _ = time.Parse(time.RFC3339, wp.Str(notes[aQueued])) // zero when unreadable: no edit turn
	}
	if r := wp.Str(notes[aRound]); roundRE.MatchString(r) {
		n, _ := strconv.Atoi(r)
		e.Round = &n
		if kind == "author" && n >= 2 {
			parts := strings.Split(wp.Str(notes[aTurnFor]), "-")
			if len(parts) == 4 && parts[0] == "resolve" && parts[1] == r && sha40RE.MatchString(parts[2]) && sha40RE.MatchString(parts[3]) {
				e.Resolution = &wp.BaseMerge{Repo: repo, Branch: branchOf(issue), Round: n, Head: parts[2], Base: parts[3]}
			}
		}
	}
	if kind == "router" || kind == "reviewer" {
		prRepo, pr, found := ref(wp.Str(notes[aPR]))
		head, base := wp.Str(labels[lHead]), wp.Str(notes[aBase])
		if !found || prRepo != repo || !sha40RE.MatchString(head) {
			return "", nil, false
		}
		if sha40RE.MatchString(base) {
			e.MergeBase = base
		} else if kind != "router" {
			return "", nil, false
		}
		e.PR, e.Head = pr, head
	}
	return sid, e, true
}

func errKind(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return "the API server cannot be reached"
	}
	return strings.TrimPrefix(fmt.Sprintf("%T", err), "*")
}

func kubeMessage(err error) string {
	var ke *kubeError
	if errors.As(err, &ke) {
		return wp.Runes(ke.msg, 300)
	}
	return errKind(err)
}

// readDefinitions are the definitions of the watched repositories (nil for one absent or
// invalid) and, for each, a note saying why. A failure to reach Kubernetes is an error: the
// caller keeps what it had.
func (s *Server) readDefinitions(ctx context.Context) (map[string]*factoryDef, map[string]string, error) {
	cm, found, err := s.kube.DefinitionConfigMap(ctx)
	if err != nil {
		return nil, nil, err
	}
	return s.readDefinitionsFrom(cm, found)
}

// readDefinitionsFrom is readDefinitions over the ConfigMap read (found false: it does not exist).
func (s *Server) readDefinitionsFrom(cm map[string]any, found bool) (map[string]*factoryDef, map[string]string, error) {
	defs, notes := map[string]*factoryDef{}, map[string]string{}
	data := strMap(cm["data"])
	for _, repo := range s.cfg.Repos {
		key := definition.Key(repo)
		text, isStr := data[key].(string)
		switch {
		case !found:
			notes[repo] = repo + ": the ConfigMap kfactory-definition does not exist"
		case !isStr:
			notes[repo] = repo + ": the ConfigMap kfactory-definition has no key " + key
		default:
			d, err := loadDefinition(text)
			if err != nil {
				notes[repo] = repo + ": the ConfigMap kfactory-definition is invalid: " + wp.Runes(strings.Join(strings.Fields(err.Error()), " "), 300)
				continue
			}
			sha := d.SourceSHA
			if sha == "" {
				sha = "-"
			}
			defs[repo] = d
			notes[repo] = fmt.Sprintf("%s: definition loaded: source=%s sha=%s", repo, d.SourceKind, sha)
		}
	}
	return defs, notes, nil
}

// refreshDefinition never fails: a definition problem must not stop the session table.
func (s *Server) refreshDefinition(ctx context.Context) {
	defs, notes, err := s.readDefinitions(ctx)
	if err != nil {
		// Kubernetes unreachable or erroring: keep the definitions already held, as the Agent list does.
		note := "cannot read the ConfigMap kfactory-definition: " + kubeMessage(err)
		if note != s.defNote[""] {
			s.mu.Lock()
			held := len(s.defs)
			s.mu.Unlock()
			s.log.warning("%s (keeping the %d definitions held)", note, held)
			s.defNote = map[string]string{"": note}
		}
		return
	}
	for _, repo := range s.cfg.Repos {
		if notes[repo] == s.defNote[repo] {
			continue
		}
		if defs[repo] != nil {
			s.log.info("%s", notes[repo])
		} else {
			s.log.warning("%s", notes[repo])
		}
	}
	s.defNote = notes
	s.mu.Lock()
	s.defs = defs
	s.mu.Unlock()
}

func (s *Server) listAgents(ctx context.Context) (map[string]*entry, error) {
	index := map[string]*entry{}
	cont := ""
	for {
		items, next, err := s.kube.ListAgents(ctx, lName+"=kfactory", 500, cont)
		if err != nil {
			return nil, err
		}
		for _, a := range items {
			if sid, e, found := s.sessionOf(a); found {
				index[sid] = e
			}
		}
		if next == "" {
			return index, nil
		}
		cont = next
	}
}

// refresh reads the definition ConfigMap and lists the Agents again unless the last read is
// younger than minAge; the whole index is replaced. On a list failure the last index stays; the
// error is logged when it changes and returned.
func (s *Server) refresh(minAge time.Duration) error {
	s.listMu.Lock()
	defer s.listMu.Unlock()
	if s.listed && s.now().Sub(s.listedAt) < minAge {
		return nil
	}
	s.listed, s.listedAt = true, s.now()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.refreshDefinition(ctx)
	index, err := s.listAgents(ctx)
	if err != nil {
		msg := kubeMessage(err)
		if msg != s.listError {
			s.mu.Lock()
			n := len(s.index)
			s.mu.Unlock()
			s.log.warning("cannot list Agents: %s (serving the last list, %d sessions)", msg, n)
			s.listError = msg
		}
		return &runtimeError{"the session cannot be looked up now; try again shortly"}
	}
	s.mu.Lock()
	changed := len(index) != len(s.index)
	for k := range index {
		if _, has := s.index[k]; !has {
			changed = true
		}
	}
	s.index = index
	s.mu.Unlock()
	if s.listError != "" || changed {
		s.log.info("sessions served: %d", len(index))
	}
	s.listError = ""
	return nil
}

// resyncLoop refreshes every Resync until ctx ends.
func (s *Server) resyncLoop(ctx context.Context) {
	for {
		_ = s.refresh(0) // logged in refresh
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.cfg.Resync):
		}
	}
}

func (s *Server) lookup(sid string) *entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.index[sid]
}

func (s *Server) definition(repo string) *factoryDef {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.defs[repo]
}

func (s *Server) session(sid string) (*entry, error) {
	if e := s.lookup(sid); e != nil {
		return e, nil
	}
	// The controller labels the Agent a moment before it sends the turn: list again at once, at
	// most once a second.
	if err := s.refresh(time.Second); err != nil {
		return nil, err
	}
	return s.lookup(sid), nil
}

// caller is who called and with what: the verified subject, the session, the GitHub token of
// the session's kind, and the definition to use for the whole call.
type caller struct {
	sub   string
	e     *entry
	token string
	d     *factoryDef
}

// identify verifies the Actor JWT first: nothing in an unverified token is logged or looked up.
func (s *Server) identify(h http.Header, action string) (*caller, error) {
	scheme, raw, _ := strings.Cut(h.Get("Authorization"), " ")
	raw = strings.TrimSpace(raw)
	if strings.ToLower(scheme) != "bearer" || strings.Count(raw, ".") != 2 {
		return nil, &deniedError{"no caller identity on the request"}
	}
	sub, err := s.verify(raw)
	if err != nil {
		reason := "invalid"
		var ve *verifyError
		if errors.As(err, &ve) {
			reason = ve.reason
		}
		s.log.info("denied reason=jwt-invalid error=%s", reason)
		return nil, &deniedError{"caller identity cannot be verified"}
	}
	m := subjectRE.FindStringSubmatch(sub)
	if m == nil || m[1] != s.cfg.Namespace {
		s.log.info("denied sub=%s action=%s reason=not-a-session-of-this-namespace", sub, action)
		return nil, &deniedError{"this caller is not a session of this installation"}
	}
	e, err := s.session(m[2])
	if err != nil {
		return nil, err
	}
	if e == nil {
		s.log.info("denied sub=%s action=%s reason=unknown-session", sub, action)
		return nil, &deniedError{"this session is not registered with kfactory"}
	}
	d := s.definition(e.Repo)
	if d == nil {
		if err := s.refresh(time.Second); err != nil { // the server may have started before the controller published it
			return nil, err
		}
		if d = s.definition(e.Repo); d == nil {
			s.log.info("refused sub=%s repo=%s action=%s reason=no-definition", sub, e.Repo, action)
			return nil, &runtimeError{notLoaded}
		}
	}
	if e.Kind == "" {
		s.log.info("denied sub=%s repo=%s action=%s role=%s reason=no-kind", sub, e.Repo, action, e.Role)
		return nil, &deniedError{"this session's Agent has no kfactory.dev/kind label, so no tool is available to it"}
	}
	if !slices.Contains(owners[action], e.Kind) {
		s.log.info("denied sub=%s repo=%s action=%s role=%s kind=%s reason=not-owned-by-kind", sub, e.Repo, action, e.Role, e.Kind)
		return nil, &deniedError{fmt.Sprintf("%s is not available to a role of kind %s", action, e.Kind)}
	}
	token := strings.TrimSpace(h.Get(tokenHeader[e.Kind]))
	if token == "" && e.Kind == "gate" { // no gate App, or an Agent made before the install had one
		token = strings.TrimSpace(h.Get(tokenHeader["author"]))
	}
	if token == "" {
		s.log.info("denied sub=%s repo=%s action=%s role=%s reason=no-credential-for-kind", sub, e.Repo, action, e.Role)
		return nil, &deniedError{"the GitHub credential for this role is missing on this route; try again later"}
	}
	return &caller{sub: sub, e: e, token: token, d: d}, nil
}
