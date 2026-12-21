package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/paurosello/kfactory/internal/catalog"
	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/onboard"
)

type result struct {
	Fields    map[string][]string `json:"fields,omitempty"`
	Version   string              `json:"version"`
	Source    string              `json:"source,omitempty"`
	Content   string              `json:"content,omitempty"`
	Topics    []catalog.Topic     `json:"topics,omitempty"`
	Sections  []catalog.Section   `json:"sections,omitempty"`
	Commands  []reference         `json:"commands,omitempty"`
	Defaults  json.RawMessage     `json:"defaults,omitempty"`
	Documents map[string]string   `json:"documents,omitempty"`
	Matches   []match             `json:"matches,omitempty"`
	Next      []string            `json:"next,omitempty"`
}
type reference struct {
	command
	Flags   []option `json:"flags,omitempty"`
	Details string   `json:"details,omitempty"`
}
type option struct {
	Name        string `json:"name"`
	Default     string `json:"default"`
	Description string `json:"description"`
}
type match struct {
	Source string `json:"source"`
	Line   int    `json:"line"`
	Text   string `json:"text"`
	Read   string `json:"read"`
}

func (r result) markdown(w io.Writer) {
	fmt.Fprintln(w, "# kfactory", r.Version)
	if r.Source != "" {
		fmt.Fprintln(w, "Source:", r.Source)
	}
	fmt.Fprintln(w, r.Content)
	for _, t := range r.Topics {
		fmt.Fprintf(w, "- %s — %s (%s)\n", t.ID, t.Title, t.Path)
	}
	for _, s := range r.Sections {
		fmt.Fprintf(w, "- %s — %s\n", s.ID, s.Title)
	}
	for _, c := range r.Commands {
		fmt.Fprintf(w, "- kfactory %s %s — %s\n", c.Name, c.Usage, c.Summary)
		for _, f := range c.Flags {
			fmt.Fprintf(w, "  - --%s (default %q) %s\n", f.Name, f.Default, f.Description)
		}
		if c.Details != "" {
			fmt.Fprintln(w, c.Details)
		}
	}
	for _, m := range r.Matches {
		location := m.Source
		if m.Line > 0 {
			location = fmt.Sprintf("%s:%d", location, m.Line)
		}
		fmt.Fprintf(w, "- %s — %s (%s)\n", location, m.Text, m.Read)
	}
	if len(r.Fields) > 0 {
		fmt.Fprintln(w, "\n## Accepted YAML keys")
		for _, name := range slices.Sorted(maps.Keys(r.Fields)) {
			fmt.Fprintf(w, "- %s: %s\n", name, strings.Join(r.Fields[name], ", "))
		}
	}
	if r.Defaults != nil {
		pretty, _ := json.MarshalIndent(r.Defaults, "", "  ")
		fmt.Fprintf(w, "\n```json\n%s\n```\n", pretty)
	}
	for _, t := range r.Topics {
		if body, ok := r.Documents[t.Path]; ok {
			fmt.Fprintf(w, "\n## %s\n\n%s\n", t.Path, body)
		}
	}
	if len(r.Next) > 0 {
		fmt.Fprintln(w, "\n## Next")
	}
	for _, next := range r.Next {
		fmt.Fprintln(w, "- kfactory llm", next)
	}
}

func guide(args []string, out, stderr io.Writer) int {
	var words []string
	var asJSON, toc bool
	var section string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			asJSON = true
		case "--toc":
			toc = true
		case "--section":
			i++
			if i == len(args) || args[i] == "" {
				fmt.Fprintln(stderr, "--section needs a heading ID")
				return 2
			}
			section = args[i]
		default:
			words = append(words, args[i])
		}
	}
	r, err := lookup(words, toc, section)
	if err != nil {
		fmt.Fprintln(stderr, "kfactory llm:", err)
		return 2
	}
	if len(words) > 0 && words[0] == "schema" {
		fmt.Fprintln(out, r.Content)
		return 0
	}
	if asJSON {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else {
		r.markdown(out)
	}
	return 0
}

func lookup(words []string, toc bool, section string) (result, error) {
	r := result{Version: version}
	index, err := sources.ReadFile("llms.txt")
	if err != nil {
		return r, err
	}
	topics, err := catalog.Index(index)
	if err != nil {
		return r, err
	}
	action, key := "", ""
	if len(words) > 0 {
		action = words[0]
		key = strings.Join(words[1:], " ")
	}
	if (toc || section != "") && ((action != "docs" && action != "tasks") || key == "" || toc && section != "") {
		return r, fmt.Errorf("use docs <topic> with either --toc or --section <id>")
	}
	switch action {
	case "", "-h", "--help", "help":
		if key != "" {
			return r, fmt.Errorf("unexpected argument %q", key)
		}
		r.Source = "llms.txt"
		intro, _, _ := strings.Cut(string(index), "## Tasks")
		r.Content = strings.TrimPrefix(intro, "# kfactory\n") + "For a repository setup run kfactory llm tasks onboard. Use tasks or docs with the IDs below. Add --json to any query.\n"
		r.Topics = topics
		r.Next = []string{"tasks <id>", "docs <id> --toc", "docs <id> --section <id>", "commands", "schema onboard", "schema find", "config", "search <text>", "full"}
	case "schema":
		schema, e := onboard.Schema(key)
		if e != nil {
			return r, e
		}
		data, e := json.Marshal(schema)
		r.Content = string(data)
		return r, e
	case "tasks", "docs":
		if key == "" {
			r.Topics = topics
			r.Next = []string{action + " <id>"}
			return r, nil
		}
		for _, t := range topics {
			if key != t.ID {
				continue
			}
			data, err := sources.ReadFile(t.Path)
			if err != nil {
				return r, err
			}
			r.Source = t.Path
			read := "docs " + key
			var headings []catalog.Section
			if path.Ext(t.Path) == ".md" {
				headings = catalog.Sections(data)
			}
			switch {
			case toc:
				r.Sections = headings
				if len(headings) == 0 {
					r.Content = "No Markdown headings."
					r.Next = []string{read}
				} else {
					r.Next = []string{read + " --section <id>"}
				}
			case section != "":
				for _, s := range headings {
					if s.ID == section {
						r.Content = string(data[s.Start:s.End])
						r.Next = []string{read + " --toc"}
						return r, nil
					}
				}
				return r, fmt.Errorf("unknown section %q; run kfactory llm %s --toc", section, read)
			default:
				r.Content = string(data)
				if len(headings) > 0 {
					r.Next = append(r.Next, read+" --toc")
				}
				if action == "tasks" {
					// Any indexed guide may provide a short task procedure as a Markdown section.
					for _, h := range headings {
						if h.ID == "quick-procedure" {
							r.Content = string(data[h.Start:h.End])
							r.Next = nil
							return r, nil
						}
					}
					for _, c := range commands() {
						if strings.Contains(string(data), "kfactory "+c.Name) {
							r.Next = append(r.Next, "commands "+c.Name)
						}
					}
					r.Next = append(r.Next, "config", "docs", "search <text>")
				}
			}
			return r, nil
		}
		return r, fmt.Errorf("unknown topic %q; run kfactory llm docs", key)
	case "commands":
		for _, c := range commands() {
			if key == "" {
				r.Commands = append(r.Commands, reference{command: c})
			} else if key == c.Name {
				r.Commands = []reference{describe(c)}
				if r.Commands[0].Details != "" {
					r.Source = "docs/cli.md"
				}
				r.Next = []string{"commands", "search " + key}
				return r, nil
			}
		}
		if key != "" {
			return r, fmt.Errorf("unknown command %q; run kfactory llm commands", key)
		}
		r.Next = []string{"commands <name>"}
	case "config", "full":
		if action == "full" && key != "" {
			return r, fmt.Errorf("full takes no arguments")
		}
		d, err := definition.LoadStarter()
		if err != nil {
			return r, err
		}
		r.Fields = definition.InputFields()
		defaults := json.RawMessage(definition.Dumps(d))
		if action == "full" {
			r.Source = "llms.txt"
			r.Content = string(index)
			r.Topics = topics
			r.Defaults = defaults
			r.Documents = map[string]string{}
			for _, t := range topics {
				data, err := sources.ReadFile(t.Path)
				if err != nil {
					return r, err
				}
				r.Documents[t.Path] = string(data)
			}
			for _, c := range commands() {
				ref := describe(c)
				ref.Details = ""
				r.Commands = append(r.Commands, ref)
			}
			return r, nil
		}
		r.Source = "internal/definition/starter"
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(defaults, &fields); err != nil {
			return r, err
		}
		switch key {
		case "":
			r.Content = "The starter definition that kfactory init writes into a repository once; the repository owns those files from then on. See the contract for validation rules."
			r.Next = []string{"config defaults"}
			for _, name := range r.Fields["factory.yaml"] {
				if _, ok := fields[name]; !ok {
					fields[name] = nil
				}
			}
			for field := range fields {
				r.Next = append(r.Next, "config "+field)
			}
			slices.Sort(r.Next)
		case "defaults":
			// Keep the resolved representation intact for full exports and targeted role queries.
			var roles map[string]json.RawMessage
			if err := json.Unmarshal(fields["roles"], &roles); err != nil {
				return r, err
			}
			fields["roles"], err = json.Marshal(slices.Sorted(maps.Keys(roles)))
			if err != nil {
				return r, err
			}
			r.Defaults, err = json.Marshal(fields)
			if err != nil {
				return r, err
			}
			r.Fields = nil
			r.Content = "Role names only. Use kfactory llm config roles for complete prompts."
			r.Next = []string{"config roles"}
		default:
			for name := range r.Fields {
				if name != key && !strings.HasPrefix(name, key+".") {
					delete(r.Fields, name)
				}
			}
			value, ok := fields[key]
			if !ok && !slices.Contains(definition.InputFields()["factory.yaml"], key) {
				return r, fmt.Errorf("unknown defaults key %q; run kfactory llm config", key)
			}
			if !ok {
				r.Content = "No starter value for " + key + "."
			}
			r.Defaults = value
			r.Next = []string{"search " + key}
		}
		r.Next = append(r.Next, "docs contract --section files", "docs contract --toc", "commands config resolve")
	case "search":
		if strings.TrimSpace(key) == "" {
			return r, fmt.Errorf("search needs text")
		}
		r.Matches, err = search(topics, strings.ToLower(key))
		if len(r.Matches) == 0 {
			r.Content = "No matches."
		}
		r.Next = []string{"docs", "commands"}
	default:
		return r, fmt.Errorf("unknown topic %q; run kfactory llm", action)
	}
	return r, err
}

func describe(c command) reference {
	ref := reference{command: c}
	if c.flags != nil {
		c.flags().VisitAll(func(f *flag.Flag) { ref.Flags = append(ref.Flags, option{f.Name, f.DefValue, f.Usage}) })
	}
	data, _ := sources.ReadFile("docs/cli.md")
	for _, s := range catalog.Sections(data) {
		if slices.Contains(strings.Split(s.Title, " and "), c.Name) {
			ref.Details = string(data[s.Start:s.End])
			break
		}
	}
	return ref
}

// Round-robin across sources so a long document cannot crowd out other guides.
func search(topics []catalog.Topic, q string) ([]match, error) {
	var groups [][]match
	var cmds []match
	for _, c := range commands() {
		line := c.Name + " " + c.Usage + " " + c.Summary
		if strings.Contains(strings.ToLower(line), q) {
			cmds = append(cmds, match{"commands", 0, line, "kfactory llm commands " + c.Name})
		}
	}
	groups = append(groups, cmds)
	for _, t := range topics {
		data, err := sources.ReadFile(t.Path)
		if err != nil {
			return nil, err
		}
		var hits []match
		var headings []catalog.Section
		if path.Ext(t.Path) == ".md" {
			headings = catalog.Sections(data)
		}
		offset := 0
		read := "kfactory llm docs " + t.ID
		for i, line := range strings.Split(string(data), "\n") {
			for len(headings) > 0 && offset >= headings[0].Start {
				read = "kfactory llm docs " + t.ID + " --section " + headings[0].ID
				headings = headings[1:]
			}
			offset += len(line) + 1
			if strings.Contains(strings.ToLower(line), q) {
				hits = append(hits, match{t.Path, i + 1, strings.TrimSpace(line), read})
				if len(hits) == 20 {
					break
				}
			}
		}
		groups = append(groups, hits)
	}
	var hits []match
	for i := 0; i < 20; i++ {
		for _, g := range groups {
			if i < len(g) {
				hits = append(hits, g[i])
				if len(hits) == 20 {
					return hits, nil
				}
			}
		}
	}
	return hits, nil
}
