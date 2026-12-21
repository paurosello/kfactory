package server

import (
	"reflect"
	"strings"
	"testing"

	wp "github.com/paurosello/kfactory/internal/writepath"
)

func TestResolveBase(t *testing.T) {
	h := newHarness(t)
	args := map[string]any{"resolutions": map[string]string{"note": "combined\n"}}
	h.refusedWith("conflict resolution turn", "resolve_base", "author", "", args)
	g := h.gh
	old := g.CommitOn("main", map[string][]byte{"note": []byte("old"), "obsolete": []byte("remove")}, "initial")
	g.Refs[branch] = old
	head := g.CommitOn(branch, map[string][]byte{"note": []byte("ours"), "new": []byte("added")}, "change\n\nKfactory-Round: 1", "obsolete")
	base := g.CommitOn("main", map[string][]byte{"note": []byte("theirs"), "unrelated": []byte("keep")}, "upstream")
	h.pr["base"].(map[string]any)["sha"] = base
	const repo = "/repos/acme/shop"
	g.Routes[[2]string{"GET", repo + "/compare/" + base + "..." + head}] = fixed(200, map[string]any{"merge_base_commit": map[string]any{"sha": old}, "commits": []any{map[string]any{"commit": map[string]any{"message": g.Commits[head].Message}}}})
	g.Routes[[2]string{"GET", repo + "/commits/" + head + "/status"}] = fixed(200, map[string]any{})
	g.Routes[[2]string{"GET", repo + "/commits/" + head + "/check-runs?per_page=100"}] = fixed(200, map[string]any{})
	notes := h.kube.agents[1]["metadata"].(map[string]any)["annotations"].(map[string]any)
	notes["kfactory.dev/turn-for"] = "resolve-2-" + head + "-" + base
	h.relist()
	feedback := h.ok("get_feedback", "author", nil)
	files := wp.List(wp.Get(feedback["base_conflicts"], "files"))
	if len(files) != 1 || wp.Get(files[0], "ancestor") != "old" || wp.Get(files[0], "head") != "ours" || wp.Get(files[0], "base") != "theirs" {
		t.Fatal(files)
	}
	if r := h.postChange("author", docsTar(), "application/x-tar", nil); r.status != 409 {
		t.Fatal(r.status)
	}
	g.TruncateTrees = true
	h.refusedWith("incomplete tree", "resolve_base", "author", "", args)
	g.TruncateTrees = false
	h.refusedWith("only the listed", "resolve_base", "author", "", map[string]any{"resolutions": map[string]string{"note": "text", "extra": "unwanted"}})
	h.refusedWith("missing or invalid", "resolve_base", "author", "", map[string]any{"resolutions": map[string]string{"extra": "unwanted"}})
	for _, call := range g.Calls {
		if call.Method != "GET" {
			t.Fatal(call)
		}
	}
	tree, commit := strings.Repeat("a", 40), strings.Repeat("b", 40)
	g.Routes[[2]string{"POST", repo + "/git/trees"}] = func(body any) (int, any) {
		changes := wp.List(wp.Get(body, "tree"))
		if wp.Get(body, "base_tree") != base || len(changes) != 3 {
			t.Fatalf("expected overlay on upstream tree: %v", body)
		}
		entries := map[string]any{}
		for _, v := range changes {
			entries[wp.Str(wp.Get(v, "path"))] = v
		}
		if wp.Get(entries["note"], "content") != "combined\n" || wp.Get(entries["new"], "sha") != wp.GitBlobSHA([]byte("added")) || entries["obsolete"] == nil || wp.Get(entries["obsolete"], "sha") != nil {
			t.Fatal(entries)
		}
		return 201, map[string]any{"sha": tree}
	}
	moved := true
	g.Routes[[2]string{"POST", repo + "/git/commits"}] = func(body any) (int, any) {
		if wp.Get(body, "tree") != tree || !reflect.DeepEqual(wp.Get(body, "parents"), []any{head, base}) || wp.LastRound(wp.Str(wp.Get(body, "message"))) != 2 {
			t.Fatal(body)
		}
		if moved {
			g.Refs["main"] = old
		}
		return 201, map[string]any{"sha": commit}
	}
	patched := false
	g.Routes[[2]string{"PATCH", repo + "/git/refs/heads/" + branch}] = func(body any) (int, any) {
		if wp.Get(body, "sha") != commit || wp.Get(body, "force") != false {
			t.Fatal(body)
		}
		patched = true
		return 200, map[string]any{}
	}
	h.refusedWith("branch moved", "resolve_base", "author", "", args)
	if patched {
		t.Fatal("moved base updated branch")
	}
	moved = false
	g.Refs["main"] = base
	if out := h.ok("resolve_base", "author", args); out["commit"] != commit || !patched {
		t.Fatal(out)
	}
	g.Refs[branch] = old
	h.refusedWith("changed|moved", "resolve_base", "author", "", args)
}
