// Package onboard provides checkout-based onboarding and read-only inspection.
package onboard

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/validate"
)

type options struct {
	root, repo, namespace, diff         string
	files, expect                       []string
	find, include                       string
	issue                               int
	apply, local, github, cluster, json bool
	out                                 io.Writer
	agentsMD, studio                    string // init's answers given as flags, "" to ask
	in                                  io.Reader
	terminal                            bool // in and out are a terminal, so init may ask
}

func Main(cmd string, args []string, out, errOut io.Writer) int {
	o := options{out: out, root: ".", in: os.Stdin, terminal: isTerminal(os.Stdin) && isTerminal(out)}
	f := o.flags(cmd, errOut)
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	rest := f.Args()
	if cmd == "explain" {
		if len(rest) == 0 {
			f.Usage()
			return 2
		}
		o.issue, _ = strconv.Atoi(rest[0])
		rest = rest[1:]
		if o.issue <= 0 {
			f.Usage()
			return 2
		}
	}
	if len(rest) > 1 {
		f.Usage()
		return 2
	}
	if len(rest) > 0 {
		o.root = rest[0]
	}
	if cmd == "init" {
		if err := o.checkAnswers(); err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
	}
	if cmd == "onboard" {
		if err := o.checkModes(); err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
	}
	if err := o.run(cmd); err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	return 0
}

func (o options) run(cmd string) error {
	switch cmd {
	case "onboard":
		if o.json {
			return o.agentReport()
		}
		return o.onboard()
	case "init":
		return o.init()
	}
	// A repository without .kfactory/factory.yaml fails here with validate.ErrNoDefinition,
	// which names kfactory init.
	d, err := validate.Load(o.root)
	if err != nil {
		if o.json {
			return o.report([]finding{{"error", err.Error()}})
		}
		return err
	}
	switch cmd {
	case "doctor":
		return o.doctor(d)
	default:
		return o.plan(d, cmd == "explain")
	}
}

func (o options) command(name string, args ...string) ([]byte, error) {
	return o.commandFor(30*time.Second, name, args...)
}

func (o options) commandFor(limit time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = o.root
	if name == "gh" {
		c.Env = append(c.Environ(), "GH_PROMPT_DISABLED=1")
		if o.repo != "" {
			c.Env = append(c.Env, "GH_REPO="+o.repo)
		}
	}
	data, err := c.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s: %w", name, ctx.Err())
	}
	if e, ok := err.(*exec.ExitError); ok {
		return nil, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(e.Stderr)))
	}
	return data, err
}

// Flags returns a fresh set with the same defaults as Main.
func Flags(cmd string) *flag.FlagSet { return new(options).flags(cmd, io.Discard) }

func (o *options) flags(cmd string, errOut io.Writer) *flag.FlagSet {
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	f.SetOutput(errOut)
	f.Usage = func() {
		tail := "[root]"
		if cmd == "explain" {
			tail = "ISSUE [root]"
		}
		fmt.Fprintf(errOut, "usage: kfactory %s [flags] %s\n", cmd, tail)
		f.PrintDefaults()
	}
	if cmd != "init" {
		f.StringVar(&o.repo, "repo", "", "GitHub OWNER/REPO (default from checkout)")
	}
	switch cmd {
	case "init":
		f.StringVar(&o.agentsMD, "agents-md", "", "yes or no: point AGENTS.md at the issue spec (default: ask on a terminal)")
		f.StringVar(&o.studio, "studio", "", "project, user or no: install the kfactory Studio skills (default: ask on a terminal)")
	case "doctor":
		f.BoolVar(&o.local, "local", false, "inspect local checkout (default)")
		f.BoolVar(&o.github, "github", false, "inspect GitHub labels, checks and protection via gh")
		f.BoolVar(&o.cluster, "cluster", false, "inspect installed resources via kubectl")
		f.StringVar(&o.namespace, "namespace", "kfactory", "installation namespace")
		f.BoolVar(&o.json, "json", false, "emit JSON")
	case "onboard":
		f.BoolVar(&o.json, "json", false, "read-only agent report (offline by default)")
		f.BoolVar(&o.github, "github", false, "with --json, sample reported checks via gh (read only)")
		f.Func("expect", "with --json, assert class:paths (repeatable, prefix with ? for hypothetical paths)", func(s string) error { o.expect = append(o.expect, s); return nil })
		f.StringVar(&o.find, "find", "", "with --json, search tracked source lines by Go regular expression")
		f.StringVar(&o.include, "include", "", "repository file glob for --find")
		f.BoolVar(&o.local, "local", false, "inspect the checkout without GitHub or Kubernetes access")
		f.BoolVar(&o.cluster, "cluster", false, "inspect installed resources via kubectl")
		f.StringVar(&o.namespace, "namespace", "kfactory", "installation namespace")
		f.BoolVar(&o.apply, "apply", false, "create missing labels on GitHub")
	case "plan":
		f.Func("files", "comma-separated paths relative to repository root; repeat for independent scenarios", func(value string) error {
			o.files = append(o.files, value)
			return nil
		})
		f.StringVar(&o.diff, "diff", "", "git revision range")
		f.IntVar(&o.issue, "issue", 0, "issue with an open factory PR")
	}
	return f
}

func (o options) checkModes() error {
	if o.repo != "" && !validRepo(o.repo) {
		return errors.New("--repo requires OWNER/REPO")
	}
	search := o.find != "" || o.include != ""
	if o.local && (o.apply || o.cluster || o.github) {
		return errors.New("--local cannot be combined with --apply, --cluster or --github")
	}
	if o.json && (o.apply || o.cluster) {
		return errors.New("--json is read-only and cannot use --apply or --cluster")
	}
	if !o.json && (o.github || len(o.expect) > 0 || search) {
		return errors.New("--github, --expect, --find and --include require --json")
	}
	if search && (o.find == "" || o.include == "" || o.github || len(o.expect) > 0) {
		return errors.New("use --find and --include together as a separate local query")
	}
	return nil
}
