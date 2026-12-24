package definition

import (
	"slices"
	"strings"
)

// CodeOwnersPaths are the places of a CODEOWNERS file, in the order GitHub looks: the first one counts.
var CodeOwnersPaths = []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS"}

// CodeOwners gives the users and the teams ("org/team") that a CODEOWNERS file names, whatever the path,
// without the @, in lower case. An owner given by email address is left out.
func CodeOwners(text string) (users, teams []string) {
	for line := range strings.Lines(text) {
		// "\ " is a space inside the pattern, which is the first field
		fields := strings.Fields(strings.ReplaceAll(line, `\ `, "_"))
		for i, f := range fields {
			if strings.HasPrefix(f, "#") {
				break
			}
			name, ok := strings.CutPrefix(strings.ToLower(f), "@")
			if i == 0 || !ok || name == "" {
				continue
			}
			list := &users
			if strings.Contains(name, "/") {
				list = &teams
			}
			if !slices.Contains(*list, name) {
				*list = append(*list, name)
			}
		}
	}
	return users, teams
}
