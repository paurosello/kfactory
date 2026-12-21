package policy

import "testing"

func TestClassifyGoModPair(t *testing.T) {
	p := Defaults()
	p.DependencyManifests = []string{"**/go.mod", "**/go.sum"}
	file := func(path, status string) File { return File{Path: path, Status: status, Additions: 1, Deletions: 1} }
	cases := []struct {
		name      string
		files     []File
		floor     string
		candidate bool
	}{
		{"go.mod alone", []File{file("go.mod", "modified")}, SecurityPatch, true},
		{"go.mod and go.sum", []File{file("go.sum", "modified"), file("go.mod", "modified")}, SecurityPatch, true},
		{"in a folder", []File{file("svc/go.mod", "modified"), file("svc/go.sum", "modified")}, SecurityPatch, true},
		{"go.sum of another folder", []File{file("svc/go.mod", "modified"), file("go.sum", "modified")}, Sensitive, false},
		{"go.sum added", []File{file("go.mod", "modified"), file("go.sum", "added")}, Sensitive, false},
		{"two go.mod", []File{file("go.mod", "modified"), file("svc/go.mod", "modified")}, Sensitive, false},
		{"with code", []File{file("go.mod", "modified"), file("go.sum", "modified"), file("main.go", "modified")}, Sensitive, false},
	}
	for _, c := range cases {
		r, err := Classify(&p, c.files)
		if err != nil || r.Floor != c.floor || r.SecurityPatchCandidate != c.candidate {
			t.Errorf("%s: %+v %v", c.name, r, err)
		}
	}
	// go.sum not listed: it is another file
	p.DependencyManifests = []string{"go.mod"}
	if r, _ := Classify(&p, []File{file("go.mod", "modified"), file("go.sum", "modified")}); r.Floor != Sensitive {
		t.Errorf("go.sum not listed: %+v", r)
	}
}
