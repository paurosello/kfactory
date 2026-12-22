// Command kfactory runs the factory and its repository tools.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/paurosello/kfactory/internal/blueprint"
	"github.com/paurosello/kfactory/internal/configcmd"
	"github.com/paurosello/kfactory/internal/controller"
	"github.com/paurosello/kfactory/internal/onboard"
	"github.com/paurosello/kfactory/internal/server"
	"github.com/paurosello/kfactory/internal/tui"
	"github.com/paurosello/kfactory/internal/validate"
	"github.com/paurosello/kfactory/internal/web"
)

// version is set at build time with -ldflags "-X main.version=<version>".
var version = "dev"

//go:generate go run ./internal/catalog/generate

type command struct {
	Name    string `json:"name"`
	Usage   string `json:"usage"`
	Summary string `json:"summary"`
	flags   func() *flag.FlagSet
	run     func([]string) int
}

func commands() []command {
	cs := []command{
		{"controller", "", "run the reconciler against GitHub and Kubernetes", nil, controller.Main},
		{"mcp-server", "", "run the agents' MCP server and the author's write path", nil, server.Main},
		{"validate", "[--hints] [root]", "check the local repository definition", nil, func(a []string) int { return validate.Main(a, os.Stdout, os.Stderr) }},
		{"tui", "[flags]", "inspect a cluster in the read-only terminal UI", tui.Flags, tui.Main},
		{"web", "[flags]", "watch live Agent activity in a read-only browser dashboard", web.Flags, web.Main},
		{"blueprint", blueprint.Usage, "open, show, send or record a check of a blueprint of issues", blueprint.Flags, func(a []string) int { return blueprint.Main(a, os.Stdout, os.Stderr) }},
		{"config resolve", "[root]", "print the resolved local configuration", nil, func(a []string) int { return configcmd.Main(a, os.Stdout, os.Stderr) }},
		{"version", "", "print the version", nil, func([]string) int { fmt.Println(version); return 0 }},
		{"llm", "[topic] [--json]", "explore embedded documentation and commands offline", nil, func(a []string) int { return guide(a, os.Stdout, os.Stderr) }},
	}
	for _, c := range []command{
		{Name: "init", Summary: "write a local repository definition"},
		{Name: "doctor", Summary: "inspect repository and installation readiness"},
		{Name: "plan", Summary: "simulate routing for files, a diff or an issue PR"},
		{Name: "explain", Summary: "inspect checks on GitHub for an issue PR", Usage: "ISSUE "},
		{Name: "onboard", Summary: "preview setup and optionally create GitHub labels"},
	} {
		c.Usage = "[flags] " + c.Usage + "[root]"
		c.flags = func() *flag.FlagSet { return onboard.Flags(c.Name) }
		c.run = func(a []string) int { return onboard.Main(c.Name, a, os.Stdout, os.Stderr) }
		cs = append(cs, c)
	}
	return cs
}

func main() {
	server.Version = version
	var usage strings.Builder
	usage.WriteString("kfactory: from a labelled issue to a pull request a person can merge.\n\nUsage:\n")
	for _, c := range commands() {
		if len(os.Args) > 1 && os.Args[1] == strings.Fields(c.Name)[0] {
			os.Exit(c.run(os.Args[2:]))
		}
		fmt.Fprintf(&usage, "  kfactory %-36s %s\n", strings.TrimSpace(c.Name+" "+c.Usage), c.Summary)
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "help", "-h", "--help":
			fmt.Print(usage.String())
			return
		default:
			fmt.Fprintf(os.Stderr, "kfactory: unknown command %q\n\n", os.Args[1])
		}
	}
	fmt.Fprint(os.Stderr, usage.String())
	os.Exit(2)
}
