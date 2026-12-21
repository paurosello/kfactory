// Package validate checks a repository's .kfactory/ files against the factory's rules, for use
// in CI:
//
//	kfactory validate [--hints] [root]     root is the repository checkout; default: .
//
// It reads <root>/.kfactory/ with definition.Load, the function the controller calls, so the
// rules are the controller's: factory.yaml, policy.yaml and one role file per role the stages
// name.
//
// Exit 0 and one line on standard output when the files are valid. Exit 1 and one line on
// standard error, naming the file and the key, when they are not, or when there is no
// .kfactory/factory.yaml (a repository has no definition until kfactory init writes one). Exit 2
// on a usage problem.
//
// --hints adds, after a valid load, a summary of the definition and hints about what the loader
// cannot see (the CI job names, CODEOWNERS, globs that match no file, ignored files). Hints never change
// the exit code.
//
// What the tests cover (main_test.go): a valid definition, a missing one, a failing case for each
// kind of file, the usage errors, and the summary and a few hints of --hints.
package validate

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/paurosello/kfactory/internal/definition"
)

// reader is the ReadFunc for definition.Load over a folder on disk. Line breaks are normalised
// (\r\n and \r become \n).
func reader(root string) definition.ReadFunc {
	return func(rel string) (string, bool, error) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		st, err := os.Stat(full)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
		if err != nil || !st.Mode().IsRegular() {
			return "", false, nil
		}
		b, err := os.ReadFile(full)
		if err != nil {
			msg := err.Error()
			var pe *fs.PathError
			if errors.As(err, &pe) {
				msg = pe.Err.Error()
			}
			if r, size := utf8.DecodeRuneInString(msg); size > 0 {
				msg = string(unicode.ToUpper(r)) + msg[size:]
			}
			return "", false, fmt.Errorf("%s: cannot be read: %s", rel, msg)
		}
		if !utf8.Valid(b) {
			return "", false, fmt.Errorf("%s: not UTF-8 text", rel)
		}
		text := strings.ReplaceAll(string(b), "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
		return text, true, nil
	}
}

// ErrNoDefinition is the error Load returns for a repository without .kfactory/factory.yaml.
var ErrNoDefinition = errors.New(definition.Path + "/factory.yaml: missing; run kfactory init to create the definition")

// Load reads the local definition as the controller does. A repository without
// .kfactory/factory.yaml has no definition: Load returns ErrNoDefinition.
func Load(root string) (*definition.Definition, error) {
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s: not a folder", root)
	}
	d, err := definition.Load(reader(root))
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, ErrNoDefinition
	}
	return d, nil
}

// Main runs the command with its arguments (without the program and command names) and returns
// the process exit code.
func Main(args []string, out, errOut io.Writer) int {
	hints := false
	var rest []string
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Fprintln(out, "usage: kfactory validate [--hints] [root]")
			return 0
		}
		if a == "--hints" {
			hints = true
			continue
		}
		rest = append(rest, a)
	}
	if len(rest) > 1 {
		fmt.Fprintln(errOut, "usage: kfactory validate [--hints] [root]")
		return 2
	}
	root := "."
	if len(rest) == 1 {
		root = rest[0]
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		fmt.Fprintf(errOut, "%s: not a folder\n", root)
		return 2
	}
	d, err := Load(root)
	if err != nil {
		fmt.Fprintf(errOut, "%s\n", err)
		return 1
	}
	roles := slices.Sorted(maps.Keys(d.Roles))
	files := "factory.yaml"
	if _, found, _ := reader(root)(definition.Path + "/policy.yaml"); found {
		files += ", policy.yaml"
	}
	fmt.Fprintf(out, "valid: %s/ (%s, roles: %s)\n", definition.Path, files, strings.Join(roles, ", "))
	if hints {
		writeSummary(out, d)
		for _, h := range Hints(root, d) {
			fmt.Fprintf(out, "hint: %s\n", h)
		}
	}
	return 0
}
