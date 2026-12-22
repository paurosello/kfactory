package writepath_test

import (
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/writepath"
	fg "github.com/paurosello/kfactory/internal/writepath/fakegithub"
)

func TestFeatureHeadMarker(t *testing.T) {
	sha := strings.Repeat("a", 40)
	if got := writepath.FeatureHead("text\r\n\r\n" + writepath.FeatureHeadMarker(sha) + "\r\n\r\nCloses #7"); got != sha {
		t.Errorf("%q", got)
	}
	for _, body := range []string{"", "Closes #7", "see " + writepath.FeatureHeadMarker(sha), writepath.FeatureHeadMarker("main")} {
		if got := writepath.FeatureHead(body); got != "" {
			t.Errorf("%q: %q", body, got)
		}
	}
}

// featureHarness: a feature branch holding a sub-issue that a person merged by hand with its round
// trailers, and its pull request opened at that commit.
func featureHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.gh.Refs[branch] = h.mainHead
	squash := h.gh.CommitOn(branch, map[string][]byte{"README.md": []byte("sub-issue\n")}, "Sub-issue (#8)\n\nKfactory-Round: 3")
	h.gh.AddPR(9, "open", true)["body"] = writepath.FeatureHeadMarker(squash) + "\n\nCloses #7"
	return h
}

func TestFeatureRoundsCountFromTheMarker(t *testing.T) {
	h := featureHarness(t)
	if _, next, err := writepath.BranchState(h.gh.GitHub(), repo, branch, "main"); err != nil || next != 2 { // as opened it is round 1
		t.Errorf("next round %d, %v", next, err)
	}
	change := func(text string) []byte {
		return fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("new.md", text)}})
	}
	h.mustApply(change("one\n"), rnd(2)) // the sub-issue's round 3 does not make it stale
	if _, next, err := writepath.BranchState(h.gh.GitHub(), repo, branch, "main"); err != nil || next != 3 {
		t.Errorf("next round %d, %v", next, err)
	}
	h.refused(change("two\n"), 409, rnd(1), nil)
	// without the marker every commit of the branch counts
	h.gh.Pulls[0]["body"] = "Closes #7"
	if _, next, err := writepath.BranchState(h.gh.GitHub(), repo, branch, "main"); err != nil || next != 3 {
		t.Errorf("next round %d, %v", next, err)
	}
}

// The first conflict round of a feature's pull request is round 2, though its commits have no
// round of their own yet.
func TestResolveFirstRoundOfAFeature(t *testing.T) {
	h := featureHarness(t)
	base := h.gh.CommitOn("main", map[string][]byte{"README.md": []byte("upstream\n")}, "upstream")
	h.gh.Pulls[0]["base"].(map[string]any)["sha"] = base
	m := writepath.BaseMerge{Repo: repo, Branch: branch, BaseBranch: "main", Head: h.gh.Refs[branch], Base: base, Round: 2}
	gh := func(method, path string, body any) (int, any, error) { // the fake gives no merge base
		status, data, err := h.gh.GitHub()(method, path, body)
		if cmp, ok := data.(map[string]any); ok && strings.Contains(path, "/compare/") {
			cmp["merge_base_commit"] = map[string]any{"sha": h.mainHead}
		}
		return status, data, err
	}
	files, err := m.Resolve(gh, h.limits(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if objs, ok := get(files, "files").([]writepath.Obj); !ok || len(objs) != 1 {
		t.Fatal(files)
	}
	m.Round = 4 // what the trailers alone would ask for
	if _, err := m.Resolve(gh, h.limits(nil), nil); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Error(err)
	}
}

func TestDescriptionWithAMarkerIsRefused(t *testing.T) {
	h := newHarness(t)
	desc := writepath.FeatureHeadMarker(h.mainHead)
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("new.md", "x\n")}, Description: &desc}), 400, rnd(1), nil)
}
