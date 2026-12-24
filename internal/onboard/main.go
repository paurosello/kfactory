// Package onboard provides checkout-based onboarding and read-only inspection.
package onboard

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/validate"
)

type options struct {
	agentsMD                            string
	root, repo, namespace, diff         string
	context                             string
	files, expect                       []string
	issue, port                         int
	noBrowser                           bool
	apply, local, github, cluster, json bool
	out                                 io.Writer
}

func Main(cmd string, args []string, out, errOut io.Writer) int {
	o := options{out: out, root: "."}
	f := o.flags(cmd, errOut)
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if cmd == "init" && o.agentsMD != "yes" && o.agentsMD != "no" {
		fmt.Fprintln(errOut, "--agents-md must be yes or no")
		return 2
	}
	rest := f.Args()
	if len(rest) > 1 {
		f.Usage()
		return 2
	}
	if len(rest) > 0 {
		o.root = rest[0]
	}
	if cmd == "onboard" {
		if err := o.checkModes(); err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
	}
	if cmd == "setup" && o.repo != "" && !validRepo(o.repo) {
		fmt.Fprintln(errOut, "--repo requires OWNER/REPO")
		return 2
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
	case "setup":
		return o.setup()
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
		return o.plan(d)
	}
}

func (o options) command(name string, args ...string) ([]byte, error) {
	return o.commandInput(nil, name, args...)
}

func (o options) commandInput(stdin []byte, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = o.root
	c.Stdin = bytes.NewReader(stdin)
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
		fmt.Fprintf(errOut, "usage: kfactory %s [flags] [root]\n", cmd)
		f.PrintDefaults()
	}
	if cmd != "init" {
		f.StringVar(&o.repo, "repo", "", "GitHub OWNER/REPO (default from checkout)")
	}
	switch cmd {
	case "init":
		f.StringVar(&o.agentsMD, "agents-md", "no", "yes or no: point AGENTS.md at the issue spec")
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
		f.BoolVar(&o.local, "local", false, "inspect the checkout without GitHub or Kubernetes access")
		f.BoolVar(&o.cluster, "cluster", false, "inspect installed resources via kubectl")
		f.StringVar(&o.namespace, "namespace", "kfactory", "installation namespace")
		f.BoolVar(&o.apply, "apply", false, "create missing labels on GitHub")
	case "setup":
		f.StringVar(&o.context, "context", "", "kubeconfig context (default: current context)")
		f.IntVar(&o.port, "port", 0, "port of the page on 127.0.0.1 (default: a free one)")
		f.BoolVar(&o.noBrowser, "no-browser", false, "print the address without opening a browser")
		f.StringVar(&o.namespace, "namespace", "kfactory", "installation namespace")
	case "plan":
		f.Func("files", "comma-separated paths relative to repository root; repeat for independent scenarios", func(value string) error {
			o.files = append(o.files, value)
			return nil
		})
		f.StringVar(&o.diff, "diff", "", "git revision range")
		f.IntVar(&o.issue, "issue", 0, "inspect issue stage and any open factory PR")
	}
	return f
}

func (o options) checkModes() error {
	if o.repo != "" && !validRepo(o.repo) {
		return errors.New("--repo requires OWNER/REPO")
	}
	if o.local && (o.apply || o.cluster || o.github) {
		return errors.New("--local cannot be combined with --apply, --cluster or --github")
	}
	if o.json && (o.apply || o.cluster) {
		return errors.New("--json is read-only and cannot use --apply or --cluster")
	}
	if !o.json && (o.github || len(o.expect) > 0) {
		return errors.New("--github and --expect require --json")
	}
	return nil
}
