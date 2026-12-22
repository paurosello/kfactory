package blueprint

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const single = `version: 1
repository: example-org/shop
issues:
  - id: pay-button
    title: Show when "Pay now" is ready to use
    body: |
      ## Problem

      Shoppers do not notice when it becomes available.

      ## Assumptions

      - The disabled look stays as it is today.
`

const plan = `# The orders export.
version: 1
repository: example-org/shop

feature:
  title: Let customers export their orders
  body: |
    Customers get their orders as a file.
issues:
  - id: store   # first
    title: Store export jobs
    body: Every export has a customer and a status.
  - id: csv
    title: Build the CSV file for an export
    waitsFor: [store]
    body: |
      One row per order.

  - id: expire
    title: Expire old exports
    waitsFor: [store]
    body: Old exports go away.
  - title: Export button
    id: button
    waitsFor:
      - csv
      - expire
    body: A button.
`

func write(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "blueprint.yaml")
	if err := os.WriteFile(p, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func load(t *testing.T, path string) *Blueprint {
	t.Helper()
	b, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRules(t *testing.T) {
	many := "version: 1\nrepository: a/b\nfeature: {title: t, body: b}\nissues:\n"
	for n := range 101 {
		many += fmt.Sprintf("  - {id: i%d, title: t, body: b}\n", n)
	}
	for _, c := range []struct{ name, text, want string }{
		{"version", strings.Replace(single, "version: 1", "version: 2", 1), "version must be 1"},
		{"repository", strings.Replace(single, "example-org/shop", "shop", 1), "OWNER/NAME"},
		{"repository path", strings.Replace(single, "example-org/shop", "a/b/../c", 1), "OWNER/NAME"},
		{"top key", single + "labels: [x]\n", `unknown key "labels"`},
		{"issue key", single + "    label: x\n", `issues[0]: unknown key "label"`},
		{"feature key", strings.Replace(plan, "  title: Let", "  name: x\n  title: Let", 1), `feature: unknown key "name"`},
		{"no issues", "version: 1\nrepository: a/b\nissues: []\n", "at least one issue"},
		{"feature without issues", "version: 1\nrepository: a/b\nfeature: {title: t, body: b}\n", "at least one issue"},
		{"two without a feature", "version: 1\nrepository: a/b\nissues: [{id: a, title: t, body: b}, {id: c, title: t, body: b}]\n", "need a feature"},
		{"too many", many, "GitHub allows 100"},
		{"id", strings.Replace(single, "pay-button", "Pay Button", 1), "id must be text"},
		{"numeric id", strings.Replace(single, "pay-button", "7", 1), "id must be text"},
		{"twice", strings.Replace(plan, "id: csv", "id: store", 1), "used twice"},
		{"unknown dependency", strings.Replace(plan, "waitsFor: [store]", "waitsFor: [stroe]", 1), "names stroe"},
		{"itself", strings.Replace(plan, "id: store   # first", "id: store\n    waitsFor: [store]", 1), "store waits for store"},
		{"cycle", strings.Replace(plan, "id: store   # first", "id: store\n    waitsFor: [button]", 1), "circular dependency: store waits for button waits for csv waits for store"},
		{"listed twice", strings.Replace(plan, "[store]", "[store, store]", 1), "each id once"},
		{"long title", strings.Replace(single, "title: ", "title: "+strings.Repeat("é", 250), 1), "1 to 256"},
		{"no title", strings.Replace(single, `title: Show when "Pay now" is ready to use`, "title: ''", 1), "title must be"},
		{"long body", strings.Replace(single, "Shoppers", strings.Repeat("x", maxBody), 1), "body must be text"},
		{"control character", strings.Replace(single, "body: |", `body: "a\eb"`+"\n    waitsFor: |", 1), "control character"},
		{"marker", strings.Replace(single, "Shoppers", "<!-- kfactory-blueprint:x", 1), "marker"},
		{"number alone", strings.Replace(single, "    title:", "    number: 3\n    title:", 1), "no sendId"},
	} {
		if _, err := Load(write(t, c.text)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	body := strings.Repeat("é", maxBody)
	b := load(t, write(t, "version: 1\nrepository: a/b\nissues: [{id: a, title: t, body: "+body+"}]\n"))
	if full := b.Issues[0].Body + "\n\n" + marker("1797932504-0123456789abcdef", &Issue{ID: strings.Repeat("a", 40)}); len([]rune(full)) > githubBody {
		t.Errorf("a body of the largest size does not fit GitHub's limit with the marker")
	}
	if got := load(t, write(t, plan)).layers(); !slices.Equal(got, []int{0, 1, 1, 2}) {
		t.Errorf("layers %v", got)
	}
}

func fill(b *Blueprint) {
	b.SendID, b.Sent = "1797932504-0123456789abcdef", true
	for n, i := range b.all() {
		i.Number = 40 + n
	}
}

// Writing back only adds lines: comments, blank lines and quoting stay.
func TestRecordKeepsTheFile(t *testing.T) {
	path := write(t, plan)
	b := load(t, path)
	hash := b.Hash()
	fill(b)
	if err := b.record(path); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var kept []string
	added := 0
	for line := range strings.Lines(string(raw)) {
		if s := strings.TrimSpace(line); strings.HasPrefix(s, "number: ") || strings.HasPrefix(s, "sendId: ") || s == "sent: true" {
			added++
			continue
		}
		kept = append(kept, line)
	}
	if strings.Join(kept, "") != plan || added != 7 {
		t.Fatalf("%d lines added:\n%s", added, raw)
	}
	again := load(t, path)
	if !again.same(b) || again.Hash() != hash {
		t.Fatal("the file reads back differently")
	}
}

func TestRecordOtherLayouts(t *testing.T) {
	for name, text := range map[string]string{
		"flow":           `{version: 1, repository: a/b, feature: {title: t, body: b}, issues: [{id: a, title: t, body: b}, {id: c, title: t, body: "x # y"}]}`,
		"no line at end": "version: 1\nrepository: a/b\nissues:\n- title: t\n  body: b\n  id: a",
		"windows":        strings.ReplaceAll(plan, "\n", "\r\n"),
		"document start": "---\n" + plan,
		"quoted id":      strings.Replace(single, "pay-button", `"pay-button"`, 1),
	} {
		path := write(t, text)
		b := load(t, path)
		fill(b)
		if err := b.record(path); err != nil {
			t.Errorf("%s: %v", name, err)
		} else if !load(t, path).same(b) {
			t.Errorf("%s: reads back differently", name)
		}
	}
}

func TestRecordRefusesAChangedFile(t *testing.T) {
	path := write(t, plan)
	b := load(t, path)
	fill(b)
	changed := strings.Replace(plan, "A button.", "Two buttons.", 1)
	if err := os.WriteFile(path, []byte(changed), 0644); err != nil {
		t.Fatal(err)
	}
	if err := b.record(path); err != errChanged {
		t.Fatalf("%v", err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != changed {
		t.Error("the file was written")
	}
}

func TestRecordKeepsAnotherSend(t *testing.T) {
	for _, text := range []string{plan, `{version: 1, repository: a/b, issues: [{id: a, title: t, body: b}]}`} {
		path := write(t, text)
		mine, theirs := load(t, path), load(t, path)
		fill(theirs)
		if err := theirs.record(path); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(path)
		mine.SendID = "1797932504-ffffffffffffffff"
		if err := mine.record(path); err == nil || !strings.Contains(err.Error(), "another send") {
			t.Errorf("another send id: %v", err)
		}
		mine.SendID = theirs.SendID
		mine.Issues[0].Number = 99
		if err := mine.record(path); err == nil {
			t.Error("another number was replaced")
		}
		if now, _ := os.ReadFile(path); string(now) != string(before) {
			t.Error("the file was written")
		}
	}
}

func TestRecordKeepsLineEndsAndComments(t *testing.T) {
	path := write(t, strings.ReplaceAll(plan, "\n", "\r\n"))
	b := load(t, path)
	fill(b)
	if err := b.record(path); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Count(string(raw), "\n") != strings.Count(string(raw), "\r\n") {
		t.Errorf("mixed line ends: %q", raw)
	}
	empty := strings.Replace(plan, "id: store   # first", "id: store   # first\n    number:   # later", 1)
	path = write(t, strings.Replace(empty, "  title: Let", "  number: null\n  title: Let", 1))
	b = load(t, path)
	fill(b)
	if err := b.record(path); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	for _, want := range []string{"# The orders export.\n", "    number: 41   # later\n", "\n  number: 40\n", "repository: example-org/shop\n\nfeature:"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("no %q in\n%s", want, raw)
		}
	}
}

func TestCheck(t *testing.T) {
	path := write(t, single)
	b := load(t, path)
	state := func(want string) {
		t.Helper()
		if c, err := readCheck(path, load(t, path)); err != nil || c.String() != want {
			t.Fatalf("%q, %v, want %q", c, err, want)
		}
	}
	state("not checked")
	if _, err := recordCheck(path, b, []string{"Criterion 2\nnames a file", "No problem"}); err != nil {
		t.Fatal(err)
	}
	state("2 findings")
	if c, _ := readCheck(path, b); c.Findings[0] != "Criterion 2 names a file" {
		t.Errorf("%q", c.Findings)
	}
	if _, err := recordCheck(path, b, nil); err != nil {
		t.Fatal(err)
	}
	state("ready")
	fill(b)
	if err := b.record(path); err != nil {
		t.Fatal(err)
	}
	state("ready") // numbers are not content
	raw, _ := os.ReadFile(path)
	_ = os.WriteFile(path, []byte(strings.Replace(string(raw), "Shoppers", "People", 1)), 0644)
	state("not checked (the file changed since the last check)")
	if _, err := recordCheck(path, b, []string{" "}); err == nil {
		t.Error("an empty finding was accepted")
	}
}

func TestAssumptions(t *testing.T) {
	for text, want := range map[string]int{
		"":                                                   0,
		"## Assumptions\n\nThe look stays.":                  1,
		"## Assumptions\n\nNone.":                            0,
		"### Assumptions made\n- a\n- b\n":                   2,
		"**Assumptions**\n\n1. a\n2. b\n3. c":                3,
		"## Assumptions\n- a\n## Waits for\n- A\n- B":        1,
		"We made assumptions here.\n- a":                     0,
		"**Assumptions:**\n- a\n\n**Relies on**\n- b\n- c\n": 1,
	} {
		if got := assumptions(text); got != want {
			t.Errorf("%q: %d, want %d", text, got, want)
		}
	}
}
