// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/elboletaire/manga-downloader/library"
)

// The library is one folder: series.yaml, the series.cache.json beside it and
// the covers folder. By default that folder is the config one, which is where
// the CLI reads series.yaml from; the LibraryDir pref moves the whole library
// somewhere else, so it can sit in a synced folder.
//
// gui.json stays in the config folder whatever the pref says, since the
// pointer can't live inside the folder it points to.

// fileIn is the series.yaml of the library folder dir, or the config folder's
// own when dir is ""
func (l *libraryState) fileIn(dir string) (string, error) {
	if dir != "" {
		return filepath.Join(dir, "series.yaml"), nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.defaultPath == "" {
		return "", errNoConfigFolder
	}

	return l.defaultPath, nil
}

// errNoConfigFolder is fileIn's error for a system with no config folder, where
// the library can only live in a folder the user names
var errNoConfigFolder = errors.New("this system has no config folder")

// The window needs no reader of its own for the folder: the library's own DTO
// carries the file's path, and the LibraryDir pref says whether it is the
// default one.

// ChooseLibraryLocation asks for the library's folder with the native picker,
// titled title, and moves the library there. "" means the picker was cancelled.
func (a *App) ChooseLibraryLocation(title string) (string, error) {
	if a.ctrl.Busy() {
		return "", a.ctrl.busyError()
	}
	dir, err := a.sink.ChooseDirectory(title, existingDir(filepath.Dir(a.ctrl.lib.filePath())))
	if err != nil || dir == "" {
		return "", err
	}

	return dir, a.SetLibraryLocation(dir)
}

// ResetLibraryLocation puts the library back in the config folder, where the
// CLI reads it from
func (a *App) ResetLibraryLocation() error { return a.SetLibraryLocation("") }

// SetLibraryLocation moves the library to dir, "" for the config folder. The folder
// is created when missing, and a series.yaml already in it is adopted as it is;
// only a folder without one gets a copy of the library in use, so a file
// another machine put there through a synced folder is never overwritten.
//
// It is refused while a load, a download or a library update runs, since those
// read the file the whole way through.
func (a *App) SetLibraryLocation(dir string) error {
	if a.ctrl.Busy() {
		return a.ctrl.busyError()
	}
	path, err := a.ctrl.lib.fileIn(dir)
	if err != nil {
		return uiErr("errors.libraryFolderFailed", map[string]any{"reason": err.Error()}, err)
	}
	if path == a.ctrl.lib.filePath() {
		return nil
	}
	if err := prepareLibraryFolder(a.ctrl.lib.filePath(), path); err != nil {
		return uiErr("errors.libraryFolderFailed", map[string]any{"reason": ioReason(err)}, err)
	}

	a.ctrl.SetPrefs(func(p *PrefsDTO) { p.LibraryDir = dir })
	a.ctrl.lib.openAt(path)
	a.save()
	// the window reads the file, its cache and the covers of the new folder
	_, _ = a.ctrl.lib.refresh(true)

	return nil
}

// prepareLibraryFolder makes the folder of to and, when it holds no series.yaml
// yet, copies the one at from into it with its cache. A folder that already has
// one is left exactly as it is.
func prepareLibraryFolder(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(to); err == nil {
		// the folder already holds a library: it is adopted, not written over
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := copyIfPresent(from, to); err != nil {
		return err
	}

	// the cache follows its file, so the titles and counts survive the move
	return copyIfPresent(library.CachePath(from), library.CachePath(to))
}

// copyIfPresent copies from to to, doing nothing when from isn't there
func copyIfPresent(from, to string) error {
	data, err := os.ReadFile(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	return os.WriteFile(to, data, 0o600)
}

// filePath is the series.yaml the library is open on
func (l *libraryState) filePath() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.path
}

// openAt points the library at the file at path and forgets everything read
// from the one before it: its rows, the notice's baseline, the probes' errors
// and the covers queued. nextID is deliberately left alone, so a probe still in
// flight finds no row of its own (probeJob.matches) and its result is dropped.
func (l *libraryState) openAt(path string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.path = path
	l.doc = nil
	l.file = nil
	l.rows = nil
	l.ioErr = false
	l.fileErr = nil
	l.defaults = baselineDefaults()
	l.namesFolder = false
	l.tags = map[int]string{}
	l.notice = nil
	// the new file is what the notice counts from, or every series in it would
	// show as just added
	l.base = nil
	l.hasBase = false
	l.view = LibraryDTO{}
	l.probes.queue = nil
	l.probes.failed = map[int]probeFailure{}
	l.covers.queue = nil
	l.covers.tried = map[coverKey]bool{}
}
