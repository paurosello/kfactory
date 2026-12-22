package blueprint

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"unicode"
)

// The result of the check skill lives next to the blueprint, in FILE.check.json, so that the
// blueprint itself holds only what is sent.

type checkRecord struct {
	Content  string   `json:"content"` // Blueprint.Hash of what was checked
	Findings []string `json:"findings"`
}

type checkState string

const (
	checkReady    checkState = "ready"
	checkFindings checkState = "findings"
	checkStale    checkState = "stale"
	checkNever    checkState = "never"
)

// Check is what is known of a blueprint's last check.
type Check struct {
	State    checkState
	Findings []string
}

func checkFile(path string) string { return path + ".check.json" }

func recordCheck(path string, b *Blueprint, findings []string) (Check, error) {
	clean := []string{}
	for _, f := range findings {
		f = strings.Join(strings.FieldsFunc(f, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
		if f == "" {
			return Check{}, errors.New("--finding needs a text")
		}
		clean = append(clean, f)
	}
	raw, err := json.MarshalIndent(checkRecord{Content: b.Hash(), Findings: clean}, "", "  ")
	if err != nil {
		return Check{}, err
	}
	if err := replaceFile(checkFile(path), append(raw, '\n')); err != nil {
		return Check{}, err
	}
	return readCheck(path, b)
}

func readCheck(path string, b *Blueprint) (Check, error) {
	raw, err := os.ReadFile(checkFile(path))
	if errors.Is(err, fs.ErrNotExist) {
		return Check{State: checkNever}, nil
	}
	if err != nil {
		return Check{}, err
	}
	var r checkRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		return Check{}, fmt.Errorf("%s: %w", checkFile(path), err)
	}
	switch {
	case r.Content != b.Hash():
		return Check{State: checkStale}, nil
	case len(r.Findings) > 0:
		return Check{State: checkFindings, Findings: r.Findings}, nil
	}
	return Check{State: checkReady}, nil
}

// String is one line for a person and for the assistant.
func (c Check) String() string {
	switch c.State {
	case checkReady:
		return "ready"
	case checkFindings:
		return plural(len(c.Findings), "finding")
	case checkStale:
		return "not checked (the file changed since the last check)"
	}
	return "not checked"
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
