package configcmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/paurosello/kfactory/internal/definition"
)

func TestResolve(t *testing.T) {
	root := t.TempDir()
	var out, errs bytes.Buffer
	if code := Main([]string{"resolve", root}, &out, &errs); code != 1 || out.Len() != 0 ||
		errs.String() != ".kfactory/factory.yaml: missing; run kfactory init to create the definition\n" {
		t.Fatalf("no definition: %d %q %q", code, out.String(), errs.String())
	}
	files, err := definition.StarterFiles()
	if err != nil {
		t.Fatal(err)
	}
	for rel, text := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	errs.Reset()
	code := Main([]string{"resolve", root}, &out, &errs)
	d, err := definition.Loads(out.String())
	if code != 0 || err != nil || d.Roles["author"].Prompt == "" || d.Source.Kind != definition.SourceRepository {
		t.Fatalf("starter: %d %v %q", code, err, errs.String())
	}
	if err := os.WriteFile(filepath.Join(root, ".kfactory", "factory.yaml"), []byte("version: 1\nextends: builtin/standard@1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errs.Reset()
	if code := Main([]string{"resolve", root}, &out, &errs); code != 1 || out.Len() != 0 || errs.Len() == 0 {
		t.Fatalf("extends: %d %q", code, errs.String())
	}
	if Main(nil, &out, &errs) != 2 {
		t.Fatal("usage")
	}
}
