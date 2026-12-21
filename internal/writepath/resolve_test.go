package writepath

import (
	"strings"
	"testing"
)

func TestBaseMergeRejectsUnsafeOverlaps(t *testing.T) {
	blob := func(s string) treeFile {
		return treeFile{sha: GitBlobSHA([]byte(s)), mode: "100644", kind: "blob", size: int64(len(s))}
	}
	snap := func(p string, f treeFile) snapshot { return snapshot{files: map[string]treeFile{p: f}} }
	for _, tc := range []struct {
		name, path string
		head, base treeFile
	}{
		{"workflow", ".github/workflows/test.yml", blob("edited"), blob("other")},
		{"modify-delete", "file", blob("edited"), treeFile{}},
		{"symlink", "file", treeFile{sha: "link", mode: "120000", kind: "blob"}, blob("other")},
		{"directory", "file", blob("edited"), treeFile{sha: "dir", mode: "040000", kind: "tree"}},
		{"oversize", "file", blob(strings.Repeat("x", ConflictFileCap+1)), blob("other")},
		{"binary", "file", blob("a\x00b"), blob("other")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := func(method, path string, body any) (int, any, error) {
				if method != "GET" || !strings.HasSuffix(path, GitBlobSHA([]byte("a\x00b"))) {
					t.Fatalf("unexpected request %s %s", method, path)
				}
				return 200, map[string]any{"encoding": "base64", "content": "YQBi"}, nil
			}
			var old snapshot
			if tc.name == "modify-delete" {
				old = snap(tc.path, blob("old"))
			}
			_, err := (BaseMerge{}).overlay(gh, DefaultLimits(), map[string]string{tc.path: "resolution"},
				old, snap(tc.path, tc.head), snap(tc.path, tc.base))
			if err == nil {
				t.Fatal("unsafe resolution accepted")
			}
		})
	}
}
