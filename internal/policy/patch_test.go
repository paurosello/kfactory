package policy

import (
	"strings"
	"testing"
)

func TestVerifiedPatch(t *testing.T) {
	e := PatchEvidence{Advisory: "Vendor bulletin 17", Sources: []string{"release notes", "upstream commit"}, Affected: "Old widget affected", Fix: "Vendor backported the fix"}
	read := func(p PatchEvidence) *PatchEvidence {
		return ReviewEvidence("pass\r\n" + p.ReviewLine() + "\r\n\r\nbody")
	}
	if read(e) == nil {
		t.Fatal("valid evidence rejected")
	}
	for _, edit := range []func(*PatchEvidence){
		func(p *PatchEvidence) { p.Advisory = " " },
		func(p *PatchEvidence) { p.Sources = nil },
		func(p *PatchEvidence) { p.Sources = []string{"notes", ""} },
		func(p *PatchEvidence) { p.Affected = "" },
		func(p *PatchEvidence) { p.Fix = "a\nb" },
		func(p *PatchEvidence) { p.Fix = strings.Repeat("x", 2001) },
	} {
		bad := e
		edit(&bad)
		if read(bad) != nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
