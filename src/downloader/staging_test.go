package downloader

import (
	"os"
	"path/filepath"
	"testing"

	cfg "explo/src/config"
)

// Plex scans the library as soon as anything changes in it, so a track
// must never sit there half-copied under its real name, and a release
// should appear in one piece rather than a track at a time.

func TestStagingRoot_DefaultIsSiblingOfDownloadDir(t *testing.T) {
	if got := stagingRoot("/data/my_music/", ""); got != "/data/.explo-staging" {
		t.Fatalf("stagingRoot = %q, want /data/.explo-staging", got)
	}
	if got := stagingRoot("/data/my_music", "/elsewhere/stage"); got != "/elsewhere/stage" {
		t.Fatalf("override ignored: %q", got)
	}
}

func TestSameDevice_TrueForTwoFoldersOnOneDisk(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := os.Mkdir(a, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(b, 0755); err != nil {
		t.Fatal(err)
	}
	same, err := sameDevice(a, b)
	if err != nil || !same {
		t.Fatalf("sameDevice = %v, %v; want true", same, err)
	}
}

func TestMoveFile_NeverExposesPartialUnderFinalName(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in", "song.flac")
	dst := filepath.Join(dir, "out", "song.flac")
	writeTestFile(t, src, "audio")

	var sawFinal, sawPart bool
	old := beforeCommit
	beforeCommit = func(part, final string) {
		_, err := os.Stat(final)
		sawFinal = err == nil
		_, err = os.Stat(part)
		sawPart = err == nil
	}
	defer func() { beforeCommit = old }()

	if err := moveFile(src, dst, false); err != nil {
		t.Fatal(err)
	}
	if sawFinal || !sawPart {
		t.Fatalf("while copying: final exists=%v, part exists=%v; want false, true", sawFinal, sawPart)
	}
	if got := readTestFile(t, dst); got != "audio" {
		t.Fatalf("dst = %q", got)
	}
	if _, err := os.Stat(dst + partSuffix); !os.IsNotExist(err) {
		t.Fatalf("part file left behind: %v", err)
	}
}

func TestPublish_RenamesWholeFolderWhenNew(t *testing.T) {
	dir := t.TempDir()
	staged := filepath.Join(dir, "stage", "Artist", "Album")
	lib := filepath.Join(dir, "lib", "Artist", "Album")
	writeTestFile(t, filepath.Join(staged, "01.flac"), "one")
	writeTestFile(t, filepath.Join(staged, "02.flac"), "two")

	conflicts, err := publish(staged, lib)
	if err != nil || conflicts != 0 {
		t.Fatalf("publish = %d, %v", conflicts, err)
	}
	if readTestFile(t, filepath.Join(lib, "01.flac")) != "one" || readTestFile(t, filepath.Join(lib, "02.flac")) != "two" {
		t.Fatal("album not published intact")
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("staged folder still there: %v", err)
	}
}

func TestPublish_MergesWithoutOverwriting(t *testing.T) {
	dir := t.TempDir()
	staged := filepath.Join(dir, "stage", "Artist", "Album")
	lib := filepath.Join(dir, "lib", "Artist", "Album")
	writeTestFile(t, filepath.Join(lib, "01.flac"), "library copy")
	writeTestFile(t, filepath.Join(staged, "01.flac"), "new copy")
	writeTestFile(t, filepath.Join(staged, "CD2", "01.flac"), "disc two")

	conflicts, err := publish(staged, lib)
	if err != nil {
		t.Fatal(err)
	}
	if conflicts != 1 {
		t.Fatalf("conflicts = %d, want 1", conflicts)
	}
	if got := readTestFile(t, filepath.Join(lib, "01.flac")); got != "library copy" {
		t.Fatalf("library file overwritten: %q", got)
	}
	if got := readTestFile(t, filepath.Join(lib, "CD2", "01.flac")); got != "disc two" {
		t.Fatalf("new disc folder not merged: %q", got)
	}
	if got := readTestFile(t, filepath.Join(staged, "01.flac")); got != "new copy" {
		t.Fatalf("conflicting staged file should stay in staging, got %q", got)
	}
	if _, err := os.Stat(filepath.Join(staged, "CD2")); !os.IsNotExist(err) {
		t.Fatalf("emptied staged folder not removed: %v", err)
	}
}

func TestRecoverStaging_DropsPartAndPublishesRest(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, ".explo-staging")
	lib := filepath.Join(dir, "lib")
	run1 := runName("slskd", lib)
	writeTestFile(t, filepath.Join(root, run1, "Artist", "Album", "01.flac"), "done")
	writeTestFile(t, filepath.Join(root, run1, "Artist", "Album", "02.flac"+partSuffix), "half")

	if err := recoverStaging(root, lib); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(lib, "Artist", "Album", "01.flac")); got != "done" {
		t.Fatalf("finished file not published: %q", got)
	}
	for _, p := range []string{
		filepath.Join(lib, "Artist", "Album", "02.flac"+partSuffix),
		filepath.Join(root, run1),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s should be gone: %v", p, err)
		}
	}
}

func TestRecoverStaging_MissingRootIsFine(t *testing.T) {
	if err := recoverStaging(filepath.Join(t.TempDir(), "nope"), t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverStaging_LeavesOtherLibrariesRuns(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, ".explo-staging")
	mine, other := filepath.Join(dir, "Weekly"), filepath.Join(dir, "Daily")
	theirs := filepath.Join(root, runName("slskd", other), "Artist", "Album", "01.flac")
	writeTestFile(t, theirs, "daily")

	if err := recoverStaging(root, mine); err != nil {
		t.Fatal(err)
	}
	if !exists(theirs) || exists(filepath.Join(mine, "Artist")) {
		t.Fatal("another library's staged release was published into this one")
	}
}

func TestPrepareStaging_RecoversAndEnables(t *testing.T) {
	base := t.TempDir()
	lib := filepath.Join(base, "music", "my_music")
	root := filepath.Join(base, "music", stagingDirName)
	writeTestFile(t, filepath.Join(root, runName("slskd", lib), "A", "B", "01.flac"), "left over")

	c := &DownloadClient{Cfg: &cfg.DownloadConfig{DownloadDir: lib + "/"}}
	c.Cfg.Slskd.MigrateDL = true
	c.prepareStaging()

	if c.staging != root {
		t.Fatalf("staging = %q, want %q", c.staging, root)
	}
	if !exists(filepath.Join(lib, "A", "B", "01.flac")) {
		t.Fatal("leftover release not recovered")
	}
}

func TestPrepareStaging_OffWhenNotOnTheLibraryDisk(t *testing.T) {
	old := deviceCheck
	deviceCheck = func(a, b string) (bool, error) { return false, nil }
	defer func() { deviceCheck = old }()

	c := &DownloadClient{Cfg: &cfg.DownloadConfig{DownloadDir: filepath.Join(t.TempDir(), "lib")}}
	c.Cfg.Slskd.MigrateDL = true
	c.prepareStaging()
	if c.staging != "" {
		t.Fatalf("staging on across disks: %q", c.staging)
	}
}

func TestPrepareStaging_UsesStagingDirSetting(t *testing.T) {
	base := t.TempDir()
	c := &DownloadClient{Cfg: &cfg.DownloadConfig{DownloadDir: filepath.Join(base, "lib"), StagingDir: filepath.Join(base, "stage")}}
	c.Cfg.Lidarr.MigrateDL = true
	c.prepareStaging()
	if c.staging != filepath.Join(base, "stage") {
		t.Fatalf("staging = %q", c.staging)
	}
}

func TestPrepareStaging_NothingWhenNoDownloaderMigrates(t *testing.T) {
	base := t.TempDir()
	c := &DownloadClient{Cfg: &cfg.DownloadConfig{DownloadDir: filepath.Join(base, "lib")}}
	c.Cfg.Slskd.MigrateDL = false
	c.prepareStaging()
	if c.staging != "" || exists(filepath.Join(base, stagingDirName)) {
		t.Fatal("staging set up although nothing is moved into the library")
	}
}
