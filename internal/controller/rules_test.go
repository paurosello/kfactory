package controller

import "testing"

// Without a router the class comes from classify, which must not call a change low that it cannot see.
func TestClassifyIncompletePatches(t *testing.T) {
	d := starterDef(t)
	file := ghFile{Filename: "docs/guide.md", Status: "modified", Additions: 1, Deletions: 1, Patch: "@@ -1 +1 @@\n-old\n+new"}
	for want, patch := range map[string]string{"low": file.Patch, "normal": ""} {
		file.Patch = patch
		if c, err := classify(d, []ghFile{file}); err != nil || c.Floor != want {
			t.Errorf("patch %q: %+v %v, want %s", patch, c, err, want)
		}
	}
}
