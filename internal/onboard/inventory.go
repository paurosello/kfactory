package onboard

import (
	"path"
	"regexp"
	"slices"
	"strings"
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
