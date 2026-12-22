package writepath

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// BaseMerge is pinned by the controller, never by tool arguments.
type BaseMerge struct {
	Repo, Branch, BaseBranch, Head, Base string
	Round                                int
}

type treeFile struct {
	sha, mode, kind string
	size            int64
}

func (f treeFile) directoryOrAbsent() bool { return f.kind == "" || f.kind == "tree" }

type snapshot struct {
	sha   string
	files map[string]treeFile
}

func (m BaseMerge) request(gh GitHub, method, path string, body any) (any, error) {
	status, data, err := gh(method, "/repos/"+m.Repo+path, body)
	if err != nil {
		return nil, err
	}
	return ok(status, data, method+" "+path)
}

func (m BaseMerge) snapshot(gh GitHub, commit string) (snapshot, error) {
	var out snapshot
	data, err := m.request(gh, "GET", "/git/commits/"+commit, nil)
	if err != nil {
		return out, err
	}
	out.sha = Str(Get(Get(data, "tree"), "sha"))
	if !shaRE.MatchString(out.sha) {
		return out, errors.New("missing tree SHA")
	}
	data, err = m.request(gh, "GET", "/git/trees/"+out.sha+"?recursive=1", nil)
	if err != nil {
		return out, err
	}
	entries := List(Get(data, "tree"))
	if entries == nil || Get(data, "truncated") != false {
		return out, errors.New("incomplete tree, decline this round")
	}
	out.files = make(map[string]treeFile, len(entries))
	for _, e := range entries {
		p := Str(Get(e, "path"))
		f := treeFile{sha: Str(Get(e, "sha")), mode: Str(Get(e, "mode")), kind: Str(Get(e, "type"))}
		if p == "" || f.kind == "" || !shaRE.MatchString(f.sha) {
			return out, errors.New("invalid tree entry")
		}
		f.size = -1
		if n, ok := size(Get(e, "size")); ok {
			f.size = n
		}
		out.files[p] = f
	}
	return out, nil
}

// current is the open pull request, as long as it, its branch and its base are the pinned ones.
func (m BaseMerge) current(gh GitHub) (map[string]any, error) {
	pr, _, err := pullRequest(gh, m.Repo, m.Branch)
	if err != nil {
		return nil, err
	}
	if pr == nil || Get(pr["head"], "sha") != m.Head || Get(pr["base"], "ref") != m.BaseBranch || Get(pr["base"], "sha") != m.Base {
		return nil, errors.New("open pull request or base changed, stop this resolution")
	}
	for branch, want := range map[string]string{m.Branch: m.Head, m.BaseBranch: m.Base} {
		sha, exists, err := refSHA(gh, m.Repo, branch)
		if err != nil {
			return nil, err
		}
		if !exists || sha != want {
			return nil, errors.New("branch moved, stop this resolution")
		}
	}
	return pr, nil
}

// Resolve returns the three versions for inspection when resolutions is nil.
// Build on the base tree, replay only PR changes, and require explicit text for
// every overlapping edit. A partial tree must never be treated as deletions.
func (m BaseMerge) Resolve(gh GitHub, lim Limits, resolutions map[string]string) (Obj, error) {
	if m.Round < 2 || !shaRE.MatchString(m.Head) || !shaRE.MatchString(m.Base) || m.Branch == m.BaseBranch {
		return nil, errors.New("invalid resolution turn")
	}
	pr, err := m.current(gh)
	if err != nil {
		return nil, err
	}
	cmp, err := m.request(gh, "GET", "/compare/"+m.Base+"..."+m.Head, nil)
	if err != nil {
		return nil, err
	}
	ancestor := Str(Get(Get(cmp, "merge_base_commit"), "sha"))
	if !shaRE.MatchString(ancestor) || ancestor == m.Base || ancestor == m.Head {
		return nil, errors.New("expected divergent branches")
	}
	// A pull request without a round is at round 1, as the controller counts it: the first commit of
	// a feature branch's pull request is a sub-issue's.
	if max(lastComparedRound(cmp, featureHead(pr)), 1)+1 != m.Round {
		return nil, errors.New("stale resolution round")
	}
	old, err := m.snapshot(gh, ancestor)
	if err != nil {
		return nil, err
	}
	head, err := m.snapshot(gh, m.Head)
	if err != nil {
		return nil, err
	}
	base, err := m.snapshot(gh, m.Base)
	if err != nil {
		return nil, err
	}
	return m.overlay(gh, lim, resolutions, old, head, base)
}

func (m BaseMerge) overlay(gh GitHub, lim Limits, resolutions map[string]string, old, head, base snapshot) (Obj, error) {
	paths := make(map[string]bool)
	for p, h := range head.files {
		if h != old.files[p] {
			paths[p] = true
		}
	}
	for p := range old.files {
		if _, ok := head.files[p]; !ok {
			paths[p] = true
		}
	}
	var changes []map[string]any
	var conflicts []Obj
	total, output := 0, 0
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		a, h, b := old.files[p], head.files[p], base.files[p]
		// Directory entries are implicit in the leaf edits. Refuse file/directory
		// collisions instead of overwriting a subtree.
		if h == b || (a.directoryOrAbsent() && h.directoryOrAbsent() && b.directoryOrAbsent()) {
			continue
		}
		if CheckPath(p) != "" || len(changes) >= lim.MaxFiles {
			return nil, errors.New("unsafe path or too many changes, decline this round")
		}
		for _, f := range []treeFile{a, h, b} {
			if f.sha != "" && (f.kind != "blob" || (f.mode != "100644" && f.mode != "100755")) {
				return nil, fmt.Errorf("unsupported file type at %q, decline this round", p)
			}
		}
		entry := map[string]any{"path": p, "type": "blob", "mode": h.mode, "sha": h.sha}
		if b == a {
			if h.sha == "" {
				entry["sha"] = nil
				entry["mode"] = a.mode
			}
		} else {
			if h.sha == "" || b.sha == "" || h.mode != b.mode || len(conflicts) >= ConflictMaxFetch/3 {
				return nil, fmt.Errorf("unsupported conflict at %q, decline this round", p)
			}
			row := Obj{{"path", p}}
			for i, f := range []treeFile{a, h, b} {
				key := []string{"ancestor", "head", "base"}[i]
				if f.sha == "" {
					row.Set(key, nil)
					continue
				}
				if f.size < 0 || f.size > int64(ConflictFileCap) || f.size > int64(ConflictTotalCap-total) {
					return nil, errors.New("conflict exceeds text limits, decline this round")
				}
				data, err := fetchBlob(gh, m.Repo, f.sha)
				if err != nil {
					return nil, err
				}
				if data == nil || int64(len(data)) != f.size || !utf8.Valid(data) || slices.Contains(data, byte(0)) {
					return nil, errors.New("unavailable or binary conflict, decline this round")
				}
				total += len(data)
				row.Set(key, string(data))
			}
			conflicts = append(conflicts, row)
			if resolutions != nil {
				text, ok := resolutions[p]
				output += len(text)
				if !ok || strings.ContainsRune(text, 0) || len(text) > ConflictFileCap || output > min(lim.MaxBytes, ConflictTotalCap) {
					return nil, fmt.Errorf("missing or invalid resolution for %q", p)
				}
				delete(entry, "sha")
				entry["content"] = text
			}
		}
		changes = append(changes, entry)
	}
	if len(conflicts) == 0 {
		return nil, errors.New("no supported overlapping edits, decline this round")
	}
	if resolutions == nil {
		return Obj{{"head", m.Head}, {"base", m.Base}, {"files", conflicts}}, nil
	}
	if len(resolutions) != len(conflicts) {
		return nil, errors.New("resolve only the listed files")
	}
	return m.publish(gh, base.sha, changes)
}

func (m BaseMerge) publish(gh GitHub, baseTree string, changes []map[string]any) (Obj, error) {
	tree, err := m.request(gh, "POST", "/git/trees", map[string]any{"base_tree": baseTree, "tree": changes})
	if err != nil {
		return nil, err
	}
	treeSHA := Str(Get(tree, "sha"))
	if !shaRE.MatchString(treeSHA) {
		return nil, errors.New("missing merged tree")
	}
	commit, err := m.request(gh, "POST", "/git/commits", map[string]any{"tree": treeSHA, "parents": []string{m.Head, m.Base}, "message": fmt.Sprintf("Resolve base branch conflicts\n\n%s: %d", Trailer, m.Round)})
	if err != nil {
		return nil, err
	}
	sha := Str(Get(commit, "sha"))
	if !shaRE.MatchString(sha) {
		return nil, errors.New("missing merge commit")
	}
	if _, err := m.current(gh); err != nil {
		return nil, err
	}
	_, err = m.request(gh, "PATCH", "/git/refs/heads/"+q(m.Branch), map[string]any{"sha": sha, "force": false})
	if err != nil {
		return nil, err
	}
	return Obj{{"commit", sha}, {"round", m.Round}}, nil
}
