package downloader

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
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

// deviceCheck is sameDevice, replaceable in tests.
var deviceCheck = sameDevice

// prepareStaging turns staging on when the staging folder shares a disk
// with the library, so publishing is a rename, and finishes anything an
// interrupted run left there. Otherwise files go straight to the library.
func (c *DownloadClient) prepareStaging() {
	c.staging = ""
	if !c.Cfg.Slskd.MigrateDL && !c.Cfg.Lidarr.MigrateDL {
		return // nothing is moved into the library by the monitor
	}
	library := filepath.Clean(c.Cfg.DownloadDir)
	root := stagingRoot(library, c.Cfg.StagingDir)
	for _, d := range []string{library, root} {
		if err := os.MkdirAll(d, 0755); err != nil {
			slog.Warn("staging off: couldn't create folder", "dir", d, "err", err)
			return
		}
	}
	same, err := deviceCheck(root, library)
	if err != nil || !same {
		slog.Warn("staging off: staging folder isn't on the same disk as the library, so tracks will appear one at a time",
			"staging", root, "library", library, "err", err)
		return
	}
	if err := recoverStaging(root, library); err != nil {
		slog.Warn("couldn't recover staged releases from an earlier run", "staging", root, "err", err)
	}
	c.staging = root
}

// runName names a monitor pass's staging folder. The library tag lets
// recovery publish a leftover run back to the library it was meant for.
func runName(service, library string) string {
	return fmt.Sprintf("%s-%s-%d", service, libraryTag(library), time.Now().UnixNano())
}

func libraryTag(library string) string {
	sum := sha1.Sum([]byte(filepath.Clean(library)))
	return hex.EncodeToString(sum[:4])
}

// recoverStaging finishes what an interrupted run for this library left
// behind: half-copied files are deleted, and everything else in each of its
// run folders is published. Other libraries' runs are left alone.
func recoverStaging(root, libraryRoot string) error {
	runs, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	tag := "-" + libraryTag(libraryRoot) + "-"
	for _, run := range runs {
		if !run.IsDir() || !strings.Contains(run.Name(), tag) {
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
	pruneEmpty(runDir)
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

// stagingRun is one monitor pass's staging folder and the library folder
// it publishes into. Paths inside dir mirror paths inside library.
type stagingRun struct {
	dir     string
	library string
}

// publishStaged publishes one staged release folder to the matching place
// in the library. It does nothing when staging is off.
func (c *DownloadClient) publishStaged(stagedDir string) error {
	run := c.run
	if run == nil {
		return nil
	}
	rel, err := filepath.Rel(run.dir, stagedDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		slog.Warn("release is not in the staging folder, leaving it", "dir", stagedDir)
		return fmt.Errorf("staged release %q is outside staging folder %q", stagedDir, run.dir)
	}
	if rel == "." {
		// No path template: tracks sit directly in the run folder.
		if err := publishRun(run.dir, run.library); err != nil {
			slog.Error("couldn't publish staged tracks", "err", err)
			return err
		}
		return nil
	}
	conflicts, err := publish(stagedDir, filepath.Join(run.library, rel))
	if err != nil {
		slog.Error("couldn't publish staged release", "dir", stagedDir, "err", err)
		return err
	}
	if conflicts > 0 {
		slog.Warn("some files were already in the library and were left in staging", "count", conflicts, "dir", stagedDir)
		return nil
	}
	slog.Info("published release to the library", "dir", filepath.Join(run.library, rel))
	removeEmptyParents(filepath.Dir(stagedDir), run.dir)
	return nil
}

// finishRun publishes whatever is still staged when a monitor pass ends,
// including releases it gave up waiting on, so nothing is stranded.
func (c *DownloadClient) finishRun() error {
	run := c.run
	c.run = nil
	if run == nil {
		return nil
	}
	if _, err := os.Stat(run.dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := publishRun(run.dir, run.library); err != nil {
		slog.Error("couldn't publish staged releases", "staging", run.dir, "err", err)
		return err
	}
	return nil
}

// removeEmptyParents removes dir and its empty parents up to, not
// including, stop.
func removeEmptyParents(dir, stop string) {
	for dir != stop && strings.HasPrefix(dir, stop+string(filepath.Separator)) {
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// pruneEmpty removes empty folders below root, deepest first.
func pruneEmpty(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i]) // fails, harmlessly, when not empty
	}
}
