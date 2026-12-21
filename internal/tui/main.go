// Package tui is kfactory's read-only terminal UI: choose a kubeconfig context and a
// repository, see the Agents working on that repository and the definition the controller
// loaded from the repository's .kfactory/ folder.
package tui

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-isatty"
	"github.com/muesli/termenv"
)

// Main runs the command with its arguments and returns the process exit code.
func Main(args []string) int {
	return run(args, os.Stdout, os.Stderr)
}

type options struct {
	kubeconfig string
	context    string
	repo       string
	refresh    time.Duration
	view       string
	once       bool
	width      int
}

func parseFlags(args []string, stderr io.Writer) (options, error) {
	var o options
	fs := o.flags(stderr)
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	switch o.view {
	case "agents", "configuration", "runs":
	default:
		return o, fmt.Errorf("--view must be agents, configuration or runs, not %q", o.view)
	}
	if o.refresh <= 0 {
		return o, errors.New("--refresh must be more than zero")
	}
	if o.width < minWidth {
		return o, fmt.Errorf("--width must be at least %d", minWidth)
	}
	return o, nil
}

func run(args []string, stdout, stderr io.Writer) int {
	o, err := parseFlags(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "kfactory tui: %v\n", err)
		return 2
	}
	reader := newKubeReader(o.kubeconfig)
	if o.once {
		return runOnce(o, reader, stdout, stderr)
	}
	r := lipgloss.NewRenderer(os.Stdout)
	// Ask the terminal for its colours now: once Bubble Tea reads the keyboard, the answer
	// would be taken as key presses and the query would wait for its timeout.
	r.ColorProfile()
	r.HasDarkBackground()
	m := newModel(reader, o.refresh, r)
	setup(m, o)
	if _, err := tea.NewProgram(m, tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintf(stderr, "kfactory tui: %v\n", err)
		return 1
	}
	return 0
}

// setup puts the flags into a fresh model.
func setup(m *Model, o options) {
	m.context, m.wantedContext = o.context, o.context
	m.wantedRepo = o.repo
	if o.view == "runs" {
		m.view = viewRuns
	} else if o.view == "configuration" {
		m.view = viewConfiguration
	}
}

// runOnce reads once and prints one frame, everything in it with no height limit.
func runOnce(o options, reader Reader, stdout, stderr io.Writer) int {
	tty := false
	if f, ok := stdout.(*os.File); ok {
		tty = isatty.IsTerminal(f.Fd())
	}
	r := lipgloss.NewRenderer(stdout)
	if !tty {
		r.SetColorProfile(termenv.Ascii)
	}
	m := newModel(reader, o.refresh, r)
	setup(m, o)
	ctx, cancel := context.WithTimeout(context.Background(), 3*readTimeout)
	defer cancel()
	snap := reader.Read(ctx, m.wantedContext)
	m.apply(snap)

	var problem string
	switch {
	case snap.Err != "":
		problem = snap.Err
	case o.context != "" && snap.Context != o.context:
		problem = fmt.Sprintf("context %q is not in the kubeconfig", o.context)
	case o.view == "runs" && snap.RunsError != "":
		problem = snap.RunsError
	case o.repo != "" && m.repo != o.repo:
		problem = fmt.Sprintf("repository %q has no Agents and no install on this cluster", o.repo)
	}
	if problem != "" {
		fmt.Fprintf(stderr, "kfactory tui: %s\n", problem)
		return 1
	}
	frame := m.render(o.width, 0)
	if !tty {
		frame = ansi.Strip(frame)
	}
	lines := strings.Split(frame, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	fmt.Fprintln(stdout, strings.Join(lines, "\n"))
	return 0
}

// Flags describes the TUI without opening a cluster connection.
func Flags() *flag.FlagSet { return new(options).flags(io.Discard) }
func (o *options) flags(stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("kfactory tui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.kubeconfig, "kubeconfig", "", "path to a kubeconfig (default: KUBECONFIG or ~/.kube/config; in-cluster config when none is found)")
	fs.StringVar(&o.context, "context", "", "kubeconfig context to start on (default: the current context)")
	fs.StringVar(&o.repo, "repo", "", "repository to start on, owner/name (default: the one with the most Agents)")
	fs.DurationVar(&o.refresh, "refresh", 5*time.Second, "how often to read the cluster")
	fs.StringVar(&o.view, "view", "agents", "view to start on: agents, configuration or runs")
	fs.BoolVar(&o.once, "once", false, "read once, print one frame as text and exit")
	fs.IntVar(&o.width, "width", 120, "width of the frame --once prints")
	fs.Usage = func() {
		fmt.Fprint(stderr, "Usage: kfactory tui [flags]\n\nA read-only terminal UI for a cluster that runs kfactory.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	return fs
}
