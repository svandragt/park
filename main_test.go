package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFoldsAtStartup(t *testing.T) {
	for sub, want := range map[string]bool{"list": true, "add": true, "sync-seed": false, "rebuild": false} {
		if got := foldsAtStartup(sub); got != want {
			t.Errorf("foldsAtStartup(%q) = %v, want %v", sub, got, want)
		}
	}
}

func TestResolvePaths(t *testing.T) {
	tests := []struct {
		name                  string
		scratch, parkDB, sync string
		wantDB, wantSync      string
	}{
		{"scratch ignores sync dir", "/s/scratch.db", "", "/sync", "/s/scratch.db", ""},
		{"scratch wins over PARK_DB", "/s/scratch.db", "/s/real.db", "", "/s/scratch.db", ""},
		{"PARK_DB keeps sync dir", "", "/s/real.db", "/sync", "/s/real.db", "/sync"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", t.TempDir())
			t.Setenv("PARK_SCRATCH_DB", tt.scratch)
			t.Setenv("PARK_DB", tt.parkDB)
			t.Setenv("PARK_SYNC_DIR", tt.sync)
			db, sync, err := resolvePaths()
			if err != nil {
				t.Fatal(err)
			}
			if db != tt.wantDB || sync != tt.wantSync {
				t.Errorf("resolvePaths() = %q, %q; want %q, %q", db, sync, tt.wantDB, tt.wantSync)
			}
		})
	}
}

func runArgs(t *testing.T, args ...string) (string, error) {
	t.Helper()
	oldArgs, oldOut := os.Args, os.Stdout
	out, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	os.Args, os.Stdout = append([]string{"park"}, args...), out
	defer func() { os.Args, os.Stdout = oldArgs, oldOut; out.Close() }()
	runErr := run()
	b, _ := os.ReadFile(out.Name())
	return string(b), runErr
}

func readDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		m[f] = string(b)
	}
	return m
}

func TestScratchDBIgnoresSyncDir(t *testing.T) {
	tmp := t.TempDir()
	syncDir := filepath.Join(tmp, "sync")
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "xdg"))
	t.Setenv("PARK_SYNC_DIR", syncDir)
	t.Setenv("PARK_SCRATCH_DB", "")
	t.Setenv("PARK_DB", filepath.Join(tmp, "real.db"))
	if _, err := runArgs(t, "add", "--name", "real-item", "--type", "task"); err != nil {
		t.Fatal(err)
	}
	before := readDir(t, syncDir)
	if len(before) == 0 {
		t.Fatal("sync dir has no log after add")
	}

	t.Setenv("PARK_SCRATCH_DB", filepath.Join(tmp, "scratch.db"))
	if _, err := runArgs(t, "add", "--name", "scratch-item", "--type", "task"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, readDir(t, syncDir)) {
		t.Error("scratch add changed the sync dir")
	}
	out, err := runArgs(t, "list")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "real-item") || !strings.Contains(out, "scratch-item") {
		t.Errorf("scratch list = %q", out)
	}
	for _, args := range [][]string{{"sync-seed"}, {"rebuild", "--yes"}} {
		if _, err := runArgs(t, args...); err == nil {
			t.Errorf("%v with PARK_SCRATCH_DB set returned nil error", args)
		}
	}
	if !reflect.DeepEqual(before, readDir(t, syncDir)) {
		t.Error("sync-seed/rebuild changed the sync dir")
	}
}
