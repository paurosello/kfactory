package blueprint

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestConcealed(t *testing.T) {
	for body, want := range map[string]int{"`<!-- shown -->`": 0, "```\n<!-- shown -->\n```": 0, "a\n\n> <!-- x -->": 1, "a\n\n[x]: y 'z'": 1} {
		if got := concealed(&Blueprint{Issues: []Issue{{ID: "a", Body: body}}}); len(got) != want {
			t.Errorf("%q: %q", body, got)
		}
	}
}

func TestCommands(t *testing.T) {
	f, path, root := newFake(t), write(t, plan), t.TempDir()
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		o := &options{out: &out, errOut: &errOut, run: f.run}
		return o.main(context.Background(), args), out.String(), errOut.String()
	}
	for _, args := range [][]string{nil, {"publish", path}, {"show"}, {"show", path, path}, {"open", path}, {"show", "--finding", "x", path}} {
		if code, _, _ := run(args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	if code, out, _ := run("checked", "--finding", "csv: names a function", path); code != 0 || out != "check: 1 finding\n" {
		t.Errorf("%d %q", code, out)
	}
	code, out, _ := run("show", "--root", root, path)
	if code != 0 || !strings.HasPrefix(out, "blueprint for example-org/shop\ncheck: 1 finding\n  finding: csv: names a function\nwarning: ") ||
		!strings.Contains(out, "\n=== issue button (waits for csv, expire)\nExport button\n\nA button.\n") {
		t.Errorf("%d %s", code, out)
	}
	if f.count != 0 {
		t.Error("show called GitHub")
	}
	if code, out, _ = run("send", "--root", root, path); code != 0 || !strings.HasPrefix(out, "outcome: sent\nparent #4 https://") {
		t.Errorf("%d %s", code, out)
	}
	f.complete(t)
	if code, out, _ = run("show", "--root", root, path); !strings.Contains(out, "Already sent as #4.") {
		t.Errorf("%d %s", code, out)
	}
	if code, _, errOut := run("send", path+"x"); code != 1 || !strings.HasPrefix(errOut, "kfactory blueprint: ") {
		t.Errorf("%d %s", code, errOut)
	}
}
