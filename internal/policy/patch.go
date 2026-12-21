package policy

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// PatchEvidence records the reviewer's decision on this head. Only the
// reviewer assesses the sources and the applicability of the fix.
type PatchEvidence struct {
	Advisory string   `json:"advisory"`
	Sources  []string `json:"sources"`
	Affected string   `json:"affected"`
	Fix      string   `json:"fix"`
}

func (e PatchEvidence) Validate() error {
	valid := func(s string, max int) bool {
		return s != "" && len(s) <= max && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
	}
	if !valid(e.Advisory, 256) || !valid(e.Affected, 2000) || !valid(e.Fix, 2000) {
		return fmt.Errorf("provide the advisory, why the base is affected and how this head fixes it")
	}
	if len(e.Sources) < 1 || len(e.Sources) > 8 {
		return fmt.Errorf("cite 1 to 8 authoritative sources")
	}
	for _, source := range e.Sources {
		if !valid(source, 1024) {
			return fmt.Errorf("provide a nonempty single-line source reference")
		}
	}
	return nil
}

// Only the server writes the line directly below the verdict. Ordinary
// review prose always begins after a blank line.
const evidencePrefix = "Verified security patch: "

func (e PatchEvidence) ReviewLine() string {
	raw, _ := json.Marshal(e)
	return evidencePrefix + string(raw)
}

func ReviewEvidence(body string) *PatchEvidence {
	_, rest, ok := strings.Cut(body, "\n")
	if !ok {
		return nil
	}
	line, _, _ := strings.Cut(rest, "\n")
	line = strings.TrimSuffix(line, "\r")
	raw, ok := strings.CutPrefix(line, evidencePrefix)
	var e PatchEvidence
	if !ok || json.Unmarshal([]byte(raw), &e) != nil || e.Validate() != nil || e.ReviewLine() != line {
		return nil
	}
	return &e
}

// SecurityCheck is the result supplied to the merge decision.
type SecurityCheck struct {
	OK      bool     `json:"ok"`
	Reasons []string `json:"reasons"`
}
