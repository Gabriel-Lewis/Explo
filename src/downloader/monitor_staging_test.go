package downloader

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	cfg "explo/src/config"
	"explo/src/models"
)

// observingStub runs a check on every album pass, so a test can look at the
// library while the rest of a release is still downloading.
type observingStub struct {
	monitorStub
	onPass func()
}

func (o *observingStub) MoveAlbumSiblings(trackDir, destDir string, track *models.Track) int {
	if o.onPass != nil {
		o.onPass()
	}
	return o.monitorStub.MoveAlbumSiblings(trackDir, destDir, track)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// stagedRun sets up a download dir with one finished primary track, a library
// and a staging root next to it.
func stagedRun(t *testing.T) (fromDir, library, staging string) {
	t.Helper()
	base := t.TempDir()
	fromDir = filepath.Join(base, "slskd")
	library = filepath.Join(base, "music", "my_music")
	staging = filepath.Join(base, "music", stagingDirName)
	writeTestFile(t, filepath.Join(fromDir, "release", "primary.flac"), "primary")
	if err := os.MkdirAll(library, 0o755); err != nil {
		t.Fatal(err)
	}
	return
}

func runStagedMonitor(t *testing.T, client *DownloadClient, m Monitor, track *models.Track) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- client.MonitorDownloads([]*models.Track{track}, m) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("MonitorDownloads() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("MonitorDownloads never returned")
	}
}

func TestMonitor_ReleaseStaysOutOfLibraryUntilComplete(t *testing.T) {
	fromDir, library, staging := stagedRun(t)
	inLibrary := filepath.Join(library, "primary.flac")

	var seenEarly bool
	stub := &observingStub{monitorStub: monitorStub{
		fakeMigrator: fakeMigrator{remaining: 3, perPass: 1},
		cfg: MonitorConfig{CheckInterval: time.Millisecond, StallDuration: time.Hour, MaxDuration: 24 * time.Hour,
			MigrateDownload: true, FromDir: fromDir, ToDir: library, Service: "slskd"},
	}}
	stub.onPass = func() { seenEarly = seenEarly || exists(inLibrary) }

	client := &DownloadClient{Cfg: &cfg.DownloadConfig{}, Downloaders: []Downloader{stub}, staging: staging}
	runStagedMonitor(t, client, stub, &models.Track{ID: "t1", Album: "A", CleanTitle: "P", File: `release\primary.flac`})

	if seenEarly {
		t.Error("track was in the library while the rest of its release was still downloading")
	}
	if got := readTestFile(t, inLibrary); got != "primary" {
		t.Fatalf("track not published: %q", got)
	}
	if entries, _ := os.ReadDir(staging); len(entries) != 0 {
		t.Errorf("staging not emptied: %v", entries)
	}
}

func TestMonitor_FallbackExitStillPublishes(t *testing.T) {
	fromDir, library, staging := stagedRun(t)
	stub := &monitorStub{
		fakeMigrator: fakeMigrator{remaining: 3, perPass: 0},
		cfg: MonitorConfig{CheckInterval: time.Millisecond, StallDuration: time.Hour, MaxDuration: 24 * time.Hour,
			FallbackAfter: 20 * time.Millisecond, MigrateDownload: true, FromDir: fromDir, ToDir: library, Service: "slskd"},
	}
	client := &DownloadClient{Cfg: &cfg.DownloadConfig{}, Downloaders: []Downloader{stub}, staging: staging}
	runStagedMonitor(t, client, stub, &models.Track{ID: "t1", Album: "A", CleanTitle: "P", File: `release\primary.flac`})

	if !exists(filepath.Join(library, "primary.flac")) {
		t.Fatal("a release still pending when the monitor gave up was stranded in staging")
	}
}

func TestTrackAlbum_PublishesSingleTrackRightAway(t *testing.T) {
	base := t.TempDir()
	run := &stagingRun{dir: filepath.Join(base, "stage", "run"), library: filepath.Join(base, "lib")}
	staged := filepath.Join(run.dir, "Artist", "Album")
	writeTestFile(t, filepath.Join(staged, "01.flac"), "x")

	client := newClient(t, &fakeMigrator{})
	client.run = run
	if _, err := client.trackAlbum(map[string]*pendingAlbum{}, "k", &pendingAlbum{
		track: &models.Track{Album: "Album"}, trackDir: t.TempDir(), destDir: staged,
	}, MonitorConfig{}); err != nil {
		t.Fatalf("trackAlbum: %v", err)
	}

	if !exists(filepath.Join(run.library, "Artist", "Album", "01.flac")) {
		t.Fatal("single track not published")
	}
	if exists(filepath.Join(run.dir, "Artist")) {
		t.Error("empty staged artist folder left behind")
	}
}

func TestMigratePendingAlbums_AbandonedReleasePublishesWhatArrived(t *testing.T) {
	base := t.TempDir()
	run := &stagingRun{dir: filepath.Join(base, "stage", "run"), library: filepath.Join(base, "lib")}
	staged := filepath.Join(run.dir, "Artist", "Album")
	writeTestFile(t, filepath.Join(staged, "01.flac"), "x")

	client := newClient(t, &fakeMigrator{remaining: 2, perPass: 0})
	client.run = run
	now := time.Now()
	pending := map[string]*pendingAlbum{"k": {
		track: &models.Track{Album: "Album"}, trackDir: t.TempDir(), destDir: staged,
		remaining: 2, startedAt: now.Add(-2 * time.Hour), lastChange: now.Add(-2 * time.Hour),
	}}
	client.migratePendingAlbums(pending, MonitorConfig{StallDuration: time.Hour}, now)

	if len(pending) != 0 {
		t.Fatal("stalled release not given up on")
	}
	if !exists(filepath.Join(run.library, "Artist", "Album", "01.flac")) {
		t.Fatal("what arrived of an abandoned release was not published")
	}
}

func TestPublishRun_SkipsEmptyFolders(t *testing.T) {
	base := t.TempDir()
	runDir := filepath.Join(base, "run")
	lib := filepath.Join(base, "lib")
	if err := os.MkdirAll(filepath.Join(runDir, "Ghost Artist", "Ghost Album"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := publishRun(runDir, lib); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(lib, "Ghost Artist")) {
		t.Error("an empty staged folder was published into the library")
	}
}

type failingPublishStub struct {
	monitorStub
	cleanupCalls int
	badDestDir   string
}

func (f *failingPublishStub) MoveDownload(srcDir, destDir, trackPath string, track *models.Track) (string, error) {
	if _, err := f.monitorStub.MoveDownload(srcDir, destDir, trackPath, track); err != nil {
		return "", err
	}
	return f.badDestDir, nil
}

func (f *failingPublishStub) Cleanup(models.Track, string) error {
	f.cleanupCalls++
	return nil
}

func TestMonitor_PublishFailureDoesNotMarkPresentOrCleanup(t *testing.T) {
	testPublishFailure(t, 0, 0)
}

func TestMonitor_FallbackPreservesUnpublishedAlbum(t *testing.T) {
	// Leave siblings pending through the first tick so fallback publishes the album.
	testPublishFailure(t, 3, time.Nanosecond)
}

func testPublishFailure(t *testing.T, remaining int, fallback time.Duration) {
	t.Helper()
	fromDir, library, staging := stagedRun(t)
	outside := t.TempDir()

	stub := &failingPublishStub{
		monitorStub: monitorStub{
			cfg: MonitorConfig{
				CheckInterval:   time.Millisecond,
				StallDuration:   time.Hour,
				MaxDuration:     24 * time.Hour,
				MigrateDownload: true,
				FromDir:         fromDir,
				ToDir:           library,
				Service:         "slskd",
			},
		},
		badDestDir: outside,
	}
	stub.fakeMigrator = fakeMigrator{remaining: remaining, perPass: 1}
	stub.cfg.FallbackAfter = fallback

	track := &models.Track{ID: "t1", Album: "A", CleanTitle: "P", File: `release\primary.flac`}
	client := &DownloadClient{Cfg: &cfg.DownloadConfig{}, Downloaders: []Downloader{stub}, staging: staging}
	runStagedMonitor(t, client, stub, track)

	if track.Present {
		t.Error("track marked Present despite staging publication failure")
	}
	if stub.cleanupCalls != 0 {
		t.Errorf("Cleanup called %d times after publish failure, want 0", stub.cleanupCalls)
	}
}

func TestMonitor_StagedReleaseNotPresentUntilPublished(t *testing.T) {
	fromDir, library, staging := stagedRun(t)
	track := &models.Track{ID: "t1", Album: "A", CleanTitle: "P", File: `release\primary.flac`}

	var presentWhileStaged bool
	stub := &observingStub{monitorStub: monitorStub{
		fakeMigrator: fakeMigrator{remaining: 2, perPass: 1},
		cfg: MonitorConfig{
			CheckInterval:   time.Millisecond,
			StallDuration:   time.Hour,
			MaxDuration:     24 * time.Hour,
			MigrateDownload: true,
			FromDir:         fromDir,
			ToDir:           library,
			Service:         "slskd",
		},
	}}
	stub.onPass = func() {
		if stub.remaining > 0 && track.Present {
			presentWhileStaged = true
		}
	}

	client := &DownloadClient{Cfg: &cfg.DownloadConfig{}, Downloaders: []Downloader{stub}, staging: staging}
	runStagedMonitor(t, client, stub, track)

	if presentWhileStaged {
		t.Error("track was marked Present while still staged waiting on album siblings")
	}
	if !track.Present {
		t.Error("track was not marked Present after staged release was published")
	}
}
