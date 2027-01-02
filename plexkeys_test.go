//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlexKeysToggle(t *testing.T) {
	p := plexKeys{t.TempDir()}
	if s := p.state(); s != plexKeysNormal {
		t.Fatalf("empty folder: state %v, want normal", s)
	}
	p.toggle()
	if s := p.state(); s != plexKeysBlocked {
		t.Fatalf("turned on: state %v, want blocked", s)
	}
	p.toggle()
	if s := p.state(); s != plexKeysNormal {
		t.Fatalf("turned off: state %v, want normal", s)
	}
	if _, err := os.Stat(p.file()); !os.IsNotExist(err) {
		t.Fatalf("turned off: the file is still there (%v)", err)
	}
}

// Line endings and a missing last one do not make it someone else's file.
func TestPlexKeysLineEndings(t *testing.T) {
	for _, text := range []string{
		strings.ReplaceAll(plexKeysMap, "\n", "\r\n"),
		strings.TrimSpace(plexKeysMap),
	} {
		p := plexKeys{t.TempDir()}
		if err := os.WriteFile(p.file(), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if s := p.state(); s != plexKeysBlocked {
			t.Errorf("%q: state %v, want blocked", text, s)
		}
	}
}

func TestPlexKeysLeavesOwnMap(t *testing.T) {
	own := strings.Replace(plexKeysMap, `"mapping": {`, `"mapping": { "KEY_STOP": "stop"`, 1)
	p := plexKeys{t.TempDir()}
	if err := os.WriteFile(p.file(), []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := p.state(); s != plexKeysUnavailable {
		t.Errorf("state %v, want unavailable", s)
	}
	p.toggle()
	if err := p.write(); err == nil {
		t.Error("write replaced a file that was there already")
	}
	if b, err := os.ReadFile(p.file()); err != nil || string(b) != own {
		t.Errorf("the user's own map changed: %q, %v", b, err)
	}
}

func TestPlexKeysWithoutPlex(t *testing.T) {
	p := plexKeys{filepath.Join(t.TempDir(), "missing")}
	if s := p.state(); s != plexKeysUnavailable {
		t.Errorf("state %v, want unavailable", s)
	}
	p.toggle()
	if _, err := os.Stat(p.dir); !os.IsNotExist(err) {
		t.Errorf("made a folder for a Plex that is not there (%v)", err)
	}
}
