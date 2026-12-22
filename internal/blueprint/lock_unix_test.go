//go:build darwin || linux

package blueprint

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// Ctrl+C in a terminal goes to the foreground process group, so gh must not be in ours.
func TestGHHasItsOwnGroup(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nps -o pgid= -p $$\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	out, err := gh(context.Background(), nil)
	if err != nil {
		t.Skip("no ps: ", err)
	}
	if group, err := strconv.Atoi(strings.TrimSpace(string(out))); err != nil || group == syscall.Getpgrp() {
		t.Errorf("gh runs in group %q, ours is %d", out, syscall.Getpgrp())
	}
}
