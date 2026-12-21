package tui

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// --once through the flag parser and the code that prints the frame, with the made-up
// fixture in place of a cluster, writing to buffers (not a terminal, so the frame must hold
// no escape codes).

// fixtureReader returns the fixture, or a failed read, and never touches a cluster.
type fixtureReader struct {
	err string
}

func (f fixtureReader) Read(_ context.Context, wanted string) Snapshot {
	at, _ := parseTime(fixtureNow)
	snap := Snapshot{Contexts: fixtureContexts, Context: fixtureContexts[0], At: at, Err: f.err}
	if wanted != "" && slices.Contains(fixtureContexts, wanted) {
		snap.Context = wanted
	}
	if f.err == "" {
		snap.Cluster = fixtureCluster()
	}
	return snap
}

func once(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	o, err := parseFlags(args, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	code := runOnce(o, fixtureReader{}, &out, &errOut)
	return out.String(), errOut.String(), code
}

func checkPlain(t *testing.T, out string, width int) {
	t.Helper()
	if strings.Contains(out, "\x1b") {
		t.Fatal("the frame holds escape codes")
	}
	for _, l := range strings.Split(out, "\n") {
		if ansi.StringWidth(l) > width {
			t.Fatalf("line wider than %d: %q", width, l)
		}
		if strings.HasSuffix(l, " ") {
			t.Fatalf("trailing spaces: %q", l)
		}
	}
}

func TestOnceAgents(t *testing.T) {
	out, errOut, code := once(t)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	checkPlain(t, out, 120)
	mustContain(t, out, "acme/shop", "[1 Agents]", "kind-demo", "author-shop-6", "Issue #15  PR #16", "Read-only. Read at 17:30:00 UTC")
}

func TestOnceConfiguration(t *testing.T) {
	out, errOut, code := once(t, "--view", "configuration", "--width", "100")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	checkPlain(t, out, 100)
	mustContain(t, out, "[2 Configuration]", "3 Route", "Stages", "Route policy: low class")
}

func TestOnceWithAnUnknownContextFails(t *testing.T) {
	_, errOut, code := once(t, "--context", "nope")
	if code != 1 || !strings.Contains(errOut, `context "nope" is not in the kubeconfig`) {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if _, errOut, code = once(t, "--context", "staging"); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
}

func TestOnceWithAnUnknownRepositoryFails(t *testing.T) {
	_, errOut, code := once(t, "--repo", "acme/nope")
	if code != 1 || !strings.Contains(errOut, "acme/nope") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	out, _, code := once(t, "--repo", "acme/site")
	if code != 0 || !strings.Contains(out, "No agents yet") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestOnceWithAFailedFixtureReadExitsOne(t *testing.T) {
	var out, errOut bytes.Buffer
	o, _ := parseFlags(nil, &errOut)
	code := runOnce(o, fixtureReader{err: "listing Agents: the server could not find the requested resource"}, &out, &errOut)
	if code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), "kfactory tui: listing Agents") {
		t.Fatalf("exit %d: %s%s", code, out.String(), errOut.String())
	}
}

func TestOnceWithAFailedReadPrintsTheErrorAndExitsOne(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"--once", "--kubeconfig", t.TempDir() + "/missing"}, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "kubeconfig:") {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
}

func TestBadFlagsExitTwo(t *testing.T) {
	for _, args := range [][]string{
		{"--view", "nope"},
		{"--refresh", "0s"},
		{"--width", "5"},
		{"extra"},
		{"--no-such-flag"},
	} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}
