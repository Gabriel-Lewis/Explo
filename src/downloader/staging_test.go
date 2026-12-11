package downloader

import (
	"os"
	"path/filepath"
	"testing"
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
	os.Mkdir(a, 0755)
	os.Mkdir(b, 0755)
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
	writeTestFile(t, filepath.Join(root, "run-1", "Artist", "Album", "01.flac"), "done")
	writeTestFile(t, filepath.Join(root, "run-1", "Artist", "Album", "02.flac"+partSuffix), "half")

	if err := recoverStaging(root, lib); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(lib, "Artist", "Album", "01.flac")); got != "done" {
		t.Fatalf("finished file not published: %q", got)
	}
	for _, p := range []string{
		filepath.Join(lib, "Artist", "Album", "02.flac"+partSuffix),
		filepath.Join(root, "run-1"),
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
