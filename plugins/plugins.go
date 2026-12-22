// Package plugins embeds the skills of the kfactory Studio plugin, which kfactory init copies
// into a repository for Codex.
package plugins

import (
	"embed"
	"io/fs"
)

//go:embed kfactory-studio/skills
var files embed.FS

// StudioSkills gives the skill files, by path under the skills folder (blueprint/SKILL.md).
func StudioSkills() (map[string]string, error) {
	const root = "kfactory-studio/skills"
	out := map[string]string{}
	err := fs.WalkDir(files, root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := files.ReadFile(p)
		out[p[len(root)+1:]] = string(b)
		return err
	})
	return out, err
}
