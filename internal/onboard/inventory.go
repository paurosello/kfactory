package onboard

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/paurosello/kfactory/internal/policy"
)

type examples struct {
	Count int      `json:"count"`
	Paths []string `json:"examples"`
}

// These groups are discovery hints only. Classification always uses the
// resolved policy. Do not infer a test runner or grant trust from a filename.
var groups = map[string]*regexp.Regexp{
	"guidance":        regexp.MustCompile(`(?i)^(agents\.md|ai_policy\.md|contributing(\..*)?|codeowners|claude\.md)$`),
	"manifests":       regexp.MustCompile(`^(go\.(mod|sum)|requirements.*\.txt|pyproject\.toml|uv\.lock|poetry\.lock|Cargo\.(toml|lock)|package(-lock)?\.json|pnpm-lock\.yaml|yarn\.lock|deno\.jsonc?|pom\.xml|build\.gradle(\.kts)?|Gemfile(\.lock)?|composer\.(json|lock)|.*\.csproj)$`),
	"build":           regexp.MustCompile(`(?i)^(dockerfile.*|makefile|justfile|build\.rs|jenkinsfile|.*\.sh|.*compose.*\.ya?ml)$`),
	"testCandidates":  regexp.MustCompile(`(?i)(^test[_-]|[_.-](test|spec)\.|Tests?\.(java|cs|kt)$)`),
	"testDirectories": regexp.MustCompile(`(?i)^(__tests__|tests?|specs?)$`),
	"fixtures":        regexp.MustCompile(`(?i)^(fixtures?|testdata|helpers?|mocks?|support|data)$`),
}

func inventory(files []string) map[string]*examples {
	// Prefer shallow examples to dependencies and nested demo projects.
	files = slices.Clone(files)
	slices.SortStableFunc(files, func(a, b string) int { return strings.Count(a, "/") - strings.Count(b, "/") })
	out := map[string]*examples{}
	for _, f := range files {
		for key, re := range groups {
			name := path.Base(f)
			if key == "fixtures" || key == "testDirectories" {
				name = path.Base(path.Dir(f))
			}
			if !re.MatchString(name) {
				continue
			}
			if out[key] == nil {
				out[key] = new(examples)
			}
			x := out[key]
			x.Count++
			if len(x.Paths) < 6 {
				x.Paths = append(x.Paths, f)
			}
		}
	}
	return out
}

type hit struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Search only explicitly selected, tracked files. Never invoke a repository
// script, execute text conversion filters, or follow links outside the root.
func (o options) searchSource() error {
	re, err := regexp.Compile(o.find)
	if err != nil {
		return err
	}
	raw, err := o.command("git", "-c", "core.fsmonitor=false", "ls-files", "-z", "--cached")
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(o.root)
	if err != nil {
		return err
	}
	defer root.Close()
	var result searchResult
	for _, file := range strings.Split(string(raw), "\x00") {
		if file == "" || !policy.MatchPath(o.include, file) {
			continue
		}
		st, e := root.Lstat(file)
		if e != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
			result.Skipped++
			continue
		}
		f, e := root.Open(file)
		if e != nil {
			result.Skipped++
			continue
		}
		data, e := io.ReadAll(io.LimitReader(f, 1<<20))
		f.Close()
		if e != nil || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			result.Skipped++
			continue
		}
		i := 0
		for line := range bytes.SplitSeq(data, []byte("\n")) {
			i++
			if !re.Match(line) {
				continue
			}
			if len(result.Hits) == 20 {
				result.Truncated = true
				return json.NewEncoder(o.out).Encode(result)
			}
			text := []rune(strings.TrimSpace(string(line)))
			if len(text) > 160 {
				text = append(text[:160], '…')
			}
			result.Hits = append(result.Hits, hit{file, i, string(text)})
		}
	}
	return json.NewEncoder(o.out).Encode(result)
}

type searchResult struct {
	Hits      []hit `json:"hits"`
	Truncated bool  `json:"truncated"`
	Skipped   int   `json:"skipped"`
}
