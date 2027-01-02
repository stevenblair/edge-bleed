//go:build windows

package main

// Keeps Plex from acting on media keys. Plex for Windows registers with
// Windows as a media player, so the keys reach it even when another player is
// meant, and it has no setting to turn that off. It does let a file in its
// input map folder replace the built-in list of media keys, so this puts an
// empty list there. Plex watches the folder and takes a change up at once.
//
// The file is the setting: it works whether or not edge-bleed is running, and
// nothing is kept in the registry. A file with anything else in it is someone's
// own map, and is never changed or deleted.

import (
	"os"
	"path/filepath"
	"strings"
)

const plexKeysMap = `{
  // Overrides Plex's own media-keys.json so that Plex ignores media keys.
  // Delete this file to give them back.
  "name": "Windows Media Keys",
  "idmatcher": "WindowsMediaKeys.*",
  "mapping": {
  }
}
`

type plexKeysState int

const (
	plexKeysNormal      plexKeysState = iota // Plex acts on media keys
	plexKeysBlocked                          // our file is in place
	plexKeysUnavailable                      // no Plex, or a map of the user's own
)

// plexKeys is the folder Plex reads input maps from. Plex makes it the first
// time it runs.
type plexKeys struct{ dir string }

var plexMediaKeys = plexKeys{filepath.Join(os.Getenv("LOCALAPPDATA"), "Plex", "inputmaps")}

func (p plexKeys) file() string { return filepath.Join(p.dir, "media-keys.json") }

func (p plexKeys) state() plexKeysState {
	if fi, err := os.Stat(p.dir); err != nil || !fi.IsDir() {
		return plexKeysUnavailable
	}
	b, err := os.ReadFile(p.file())
	if os.IsNotExist(err) {
		return plexKeysNormal
	}
	text := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
	if err != nil || text != strings.TrimSpace(plexKeysMap) {
		return plexKeysUnavailable
	}
	return plexKeysBlocked
}

// toggle blocks media keys in Plex, or gives them back.
func (p plexKeys) toggle() {
	var err error
	done := ""
	switch p.state() {
	case plexKeysNormal:
		done, err = "media keys blocked in Plex", p.write()
	case plexKeysBlocked:
		done, err = "media keys given back to Plex", os.Remove(p.file())
	default:
		return
	}
	if err != nil {
		logf("could not change Plex's media keys: %v", err)
		return
	}
	logf("%s", done)
}

// write adds the file, and fails if there is one already.
func (p plexKeys) write() error {
	f, err := os.OpenFile(p.file(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(plexKeysMap)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p.file()) // half a file would count as the user's own
	}
	return err
}
