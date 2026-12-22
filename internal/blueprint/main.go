// Package blueprint is kfactory blueprint, the local half of kfactory Studio: it checks a
// blueprint file (one issue, or a feature split into sub-issues), shows it to the person it is
// for, and creates the issues on GitHub with that person's own gh login once they approve.
//
// Nothing here talks to the factory or a cluster, and nothing reaches GitHub before a send.
package blueprint

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

// Usage is the command's arguments, for the command list.
const Usage = "ACTION [flags] FILE"

type options struct {
	root     string
	findings []string

	out, errOut io.Writer
	run         Runner
}

// Flags describes the flags of every action, for the command reference.
func Flags() *flag.FlagSet {
	return new(options).flags("", io.Discard)
}

func (o *options) flags(action string, errOut io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("kfactory blueprint "+action, flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {
		what := action
		if what == "" {
			what = "show|send|checked"
		}
		fmt.Fprintf(errOut, "usage: kfactory blueprint %s [flags] FILE\n", what)
		fs.PrintDefaults()
	}
	if action != "checked" {
		fs.StringVar(&o.root, "root", ".", "checkout of the blueprint's repository, for its label and settings")
	}
	if action == "checked" || action == "" {
		fs.Func("finding", "with checked, one thing that does not meet the issue spec (repeatable); none records it as ready", func(s string) error {
			o.findings = append(o.findings, s)
			return nil
		})
	}
	return fs
}

// Main runs the command with its arguments and returns the exit code.
func Main(args []string, out, errOut io.Writer) int {
	o := &options{out: out, errOut: errOut, run: gh}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return o.main(ctx, args)
}

func (o *options) main(ctx context.Context, args []string) int {
	actions := map[string]func(context.Context, string, *Blueprint) error{
		"show": o.show, "send": o.send, "checked": o.checked}
	if len(args) == 0 || actions[args[0]] == nil {
		o.flags("", o.errOut).Usage()
		if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
			return 0
		}
		return 2
	}
	fs := o.flags(args[0], o.errOut)
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	file := fs.Arg(0)
	b, err := Load(file)
	if err == nil {
		err = actions[args[0]](ctx, file, b)
	}
	if err != nil {
		fmt.Fprintf(o.errOut, "kfactory blueprint: %v\n", err)
		return 1
	}
	return 0
}

func (o *options) log(s string) { fmt.Fprintln(o.errOut, s) }

func (o *options) show(_ context.Context, file string, b *Blueprint) error {
	check, err := readCheck(file, b)
	if err != nil {
		return err
	}
	c := inspect(o.root, b)
	fmt.Fprintf(o.out, "blueprint for %s\ncheck: %s\n", b.Repository, check)
	for _, f := range check.Findings {
		fmt.Fprintf(o.out, "  finding: %s\n", f)
	}
	for _, w := range c.Warnings {
		fmt.Fprintf(o.out, "warning: %s\n", w)
	}
	for _, i := range b.all() {
		name := "issue " + i.ID
		if i.ID == "" {
			name = "parent issue"
		}
		if i.Number != 0 {
			name += fmt.Sprintf(" #%d", i.Number)
		}
		if len(i.WaitsFor) > 0 {
			name += " (waits for " + strings.Join(i.WaitsFor, ", ") + ")"
		}
		fmt.Fprintf(o.out, "\n=== %s\n%s\n\n%s\n", name, i.Title, i.Body)
	}
	last := footer(b, c.Label)
	if b.Sent {
		last = fmt.Sprintf("Already sent as #%d.", b.all()[0].Number)
	}
	fmt.Fprintf(o.out, "\n%s\n", last)
	return nil
}

func (o *options) send(ctx context.Context, file string, b *Blueprint) error {
	c := inspect(o.root, b)
	for _, w := range c.Warnings {
		o.log("warning: " + w)
	}
	sent, err := newSender(o.run, b, o.log).send(ctx, file, b.Hash(), c.Label)
	if err != nil {
		return err
	}
	fmt.Fprintln(o.out, "outcome: sent")
	printSent(o.out, sent)
	return nil
}

func (o *options) checked(_ context.Context, file string, b *Blueprint) error {
	check, err := recordCheck(file, b, o.findings)
	if err != nil {
		return err
	}
	fmt.Fprintf(o.out, "check: %s\n", check)
	return nil
}

func footer(b *Blueprint, label string) string {
	if b.Feature == nil {
		return "Creates 1 issue with the label " + label + "."
	}
	return fmt.Sprintf("Creates 1 parent issue and %s. The label %s goes on the parent, last.", plural(len(b.Issues), "sub-issue"), label)
}

func printSent(out io.Writer, sent []Sent) {
	for _, s := range sent {
		name := s.ID
		if name == "" {
			name = "parent"
		}
		fmt.Fprintf(out, "%s #%d %s\n", name, s.Number, s.URL)
	}
}
