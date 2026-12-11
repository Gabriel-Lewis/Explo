package downloader

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// partSuffix marks a file still being copied. Plex ignores the extension,
// and recovery deletes any it finds, since a crash mid-copy leaves one.
const partSuffix = ".part"

// stagingDirName is the default staging folder, created next to the
// download directory so it shares its disk but sits outside the library.
const stagingDirName = ".explo-staging"

// beforeCommit runs just before a finished copy is renamed into place.
// Tests use it to look at the destination mid-move.
var beforeCommit = func(part, final string) {}

// stagingRoot is where releases are assembled before they're published.
func stagingRoot(downloadDir, override string) string {
	if override != "" {
		return filepath.Clean(override)
	}
	return filepath.Join(filepath.Dir(filepath.Clean(downloadDir)), stagingDirName)
}

// sameDevice reports whether two existing paths are on one filesystem, so
// a rename between them is a single atomic step.
func sameDevice(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	as, ok1 := ai.Sys().(*syscall.Stat_t)
	bs, ok2 := bi.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 {
		return false, errors.New("can't read device numbers")
	}
	return as.Dev == bs.Dev, nil
}

// publish moves a staged folder into the library. A folder the library
// doesn't have yet arrives with one rename, so Plex sees it whole. One it
// already has is merged file by file, and an existing library file is never
// overwritten: the staged copy stays in staging and is counted as a conflict.
// Emptied staging folders are removed.
func publish(src, dst string) (int, error) {
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return 0, err
		}
		return 0, os.Rename(src, dst)
	}
	info, err := os.Lstat(src)
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		slog.Warn("staged file already in the library, keeping the library copy", "file", dst, "staged", src)
		return 1, nil
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return 0, err
	}
	var conflicts int
	for _, e := range entries {
		n, err := publish(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()))
		conflicts += n
		if err != nil {
			return conflicts, err
		}
	}
	if conflicts == 0 {
		if err := os.Remove(src); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
	}
	return conflicts, nil
}

// recoverStaging finishes what an interrupted run left behind: half-copied
// files are deleted, and everything else in each run folder is published.
func recoverStaging(root, libraryRoot string) error {
	runs, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, run := range runs {
		if !run.IsDir() {
			continue
		}
		runDir := filepath.Join(root, run.Name())
		err := filepath.WalkDir(runDir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, partSuffix) {
				return os.Remove(p)
			}
			return err
		})
		if err != nil {
			return fmt.Errorf("clearing partial files in %s: %w", runDir, err)
		}
		if err := publishRun(runDir, libraryRoot); err != nil {
			return err
		}
		slog.Info("published releases left in staging by an earlier run", "run", run.Name())
	}
	return nil
}

// publishRun publishes every top-level entry of a run folder into the
// library, then removes the run folder if nothing was held back.
func publishRun(runDir, libraryRoot string) error {
	entries, err := os.ReadDir(runDir)
	if err != nil {
		return err
	}
	var conflicts int
	for _, e := range entries {
		n, err := publish(filepath.Join(runDir, e.Name()), filepath.Join(libraryRoot, e.Name()))
		conflicts += n
		if err != nil {
			return err
		}
	}
	if conflicts > 0 {
		slog.Warn("some staged files were already in the library and were left in staging",
			"count", conflicts, "staging", runDir)
		return nil
	}
	return os.Remove(runDir)
}
