// Package blueprint is kfactory blueprint, the local half of kfactory Studio: it checks a
// blueprint file (one issue, or a feature split into sub-issues), shows it to the person it is
// for, and creates the issues on GitHub with that person's own gh login once they approve.
//
// Nothing here talks to the factory or a cluster, and nothing reaches GitHub before a send. The
// tests use a fake gh; no send has been run against GitHub.
package blueprint

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
)

// Usage is the command's arguments, for the command list.
const Usage = "ACTION [flags] FILE"

type options struct {
	root      string
	port      int
	noBrowser bool
	findings  []string

	out, errOut io.Writer
	run         Runner
	browse      func(url string) error
}

// Flags describes the flags of every action, for the command reference.
func Flags() *flag.FlagSet {
	o := new(options)
	fs := o.flags("", io.Discard)
	return fs
}

func (o *options) flags(action string, errOut io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("kfactory blueprint "+action, flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {
		what := action
		if what == "" {
			what = "open|show|send|checked"
		}
		fmt.Fprintf(errOut, "usage: kfactory blueprint %s [flags] FILE\n", what)
		fs.PrintDefaults()
	}
	if action != "checked" {
		fs.StringVar(&o.root, "root", ".", "checkout of the blueprint's repository, for its label and settings")
	}
	if action == "open" || action == "" {
		fs.IntVar(&o.port, "port", 8090, "HTTP port on 127.0.0.1; the next free one is used when it is busy")
		fs.BoolVar(&o.noBrowser, "no-browser", false, "print the address without opening a browser")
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
	o := &options{out: out, errOut: errOut, run: gh, browse: openBrowser}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return o.main(ctx, args)
}

func (o *options) main(ctx context.Context, args []string) int {
	actions := map[string]func(context.Context, string, *Blueprint) error{
		"open": o.open, "show": o.show, "send": o.send, "checked": o.checked}
	if len(args) == 0 || actions[args[0]] == nil {
		fmt.Fprintf(o.errOut, "usage: kfactory blueprint open|show|send|checked [flags] FILE\n")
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
	if fs.NArg() != 1 || (args[0] == "open" && (o.port < 1 || o.port > 65535)) {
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

func (o *options) open(ctx context.Context, file string, b *Blueprint) error {
	if b.Sent {
		return fmt.Errorf("this blueprint was already sent as #%d", b.all()[0].Number)
	}
	l, err := listen(o.port)
	if err != nil {
		return err
	}
	defer l.Close()
	p := &preview{path: file,
		info: func(b *Blueprint) checkout { return inspect(o.root, b) },
		send: func(ctx context.Context, b *Blueprint, hash, label string) ([]Sent, error) {
			sent, err := newSender(o.run, b, o.log).send(ctx, file, hash, label)
			if err != nil {
				o.log("send: " + err.Error())
			}
			return sent, err
		}}
	got, err := p.serve(ctx, l, func(url string) {
		fmt.Fprintf(o.out, "blueprint: %s\n", url)
		if !o.noBrowser {
			if err := o.browse(url); err != nil {
				o.log("open the address in a browser: " + err.Error())
			}
		}
	})
	if errors.Is(err, context.Canceled) {
		if now, err := Load(file); err != nil || now.partial() {
			return errors.New("closed without an answer. " + partialNote)
		}
		return errors.New("closed without an answer; nothing was sent")
	}
	if err != nil {
		return err
	}
	if got.Note != "" {
		if now, err := Load(file); err == nil && now.partial() {
			o.log("note: " + partialNote)
		}
		fmt.Fprintf(o.out, "outcome: changes\n%s\n", got.Note)
		return nil
	}
	fmt.Fprintln(o.out, "outcome: sent")
	printSent(o.out, got.Sent)
	return nil
}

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

func openBrowser(url string) error {
	name, args := "xdg-open", []string{url}
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	}
	c := exec.Command(name, args...)
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}
