package definition

import (
	"slices"
	"testing"
)

func TestCodeOwners(t *testing.T) {
	users, teams := CodeOwners("# * @commented\n" +
		"* @Olga @example-org/Core olga@example.com # @remark\r\n" +
		"\n/docs/ @dora @olga\n" +
		"/no-owner/\n@scope/package @pia\n" +
		"/a\\ @file.txt @finn")
	if want := []string{"olga", "dora", "pia", "finn"}; !slices.Equal(users, want) {
		t.Errorf("users %q, want %q", users, want)
	}
	if want := []string{"example-org/core"}; !slices.Equal(teams, want) {
		t.Errorf("teams %q, want %q", teams, want)
	}
}

func TestStartApproval(t *testing.T) {
	d, err := factoryWith(t, "startApproval: codeowners\n")
	if err != nil || d.StartApproval != StartByCodeOwners {
		t.Fatalf("%v %v", d, err)
	}
	again, err := Loads(Dumps(d))
	if err != nil || again.StartApproval != StartByCodeOwners {
		t.Errorf("after the ConfigMap: %v %v", again, err)
	}
	for _, bad := range []string{"startApproval: anyone\n", "startApproval: true\n", "startApproval:\n", "startApproval: [codeowners]\n"} {
		if _, err := factoryWith(t, bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// factoryWith loads the starter with a line added to its factory.yaml.
func factoryWith(t *testing.T, line string) (*Definition, error) {
	t.Helper()
	files, err := StarterFiles()
	if err != nil {
		t.Fatal(err)
	}
	files[Path+"/factory.yaml"] += "\n" + line
	return Load(func(p string) (string, bool, error) { text, ok := files[p]; return text, ok, nil })
}
