package definition

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// ConfigMap is the ConfigMap the controller publishes each watched repository's definition in,
// for the MCP server and the web dashboard to read; one key per repository (Key).
const ConfigMap = "kfactory-definition"

var repoNameRE = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

// ParseRepos reads a list of owner/name repositories separated by commas or whitespace: at least
// one, each once (case is ignored, as GitHub does), in the order given.
func ParseRepos(raw string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, r := range strings.FieldsFunc(raw, func(c rune) bool { return c == ',' || unicode.IsSpace(c) }) {
		if !repoNameRE.MatchString(r) {
			return nil, fmt.Errorf("%q is not owner/name", r)
		}
		if k := strings.ToLower(r); !seen[k] {
			seen[k] = true
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no repository given")
	}
	return out, nil
}

// Key is the key of a repository's definition in the ConfigMap kfactory-definition:
// "<owner>.<name>.json". An owner never holds a dot, so the first dot ends it.
func Key(repo string) string { return strings.Replace(repo, "/", ".", 1) + ".json" }

// RepoOfKey is the repository a ConfigMap key names, or "" when it is not a Key.
func RepoOfKey(key string) string {
	base, ok := strings.CutSuffix(key, ".json")
	owner, name, found := strings.Cut(base, ".")
	if !ok || !found || !repoNameRE.MatchString(owner+"/"+name) {
		return ""
	}
	return owner + "/" + name
}
