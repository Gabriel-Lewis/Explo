package downloader

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	cfg "explo/src/config"
	"explo/src/models"
)

func TestLidarrMonitor_WaitsForImportHistoryBeforeMigrating(t *testing.T) {
	var polls atomic.Int32
	var deleteCalls atomic.Int32

	rootDir := t.TempDir()
	lidarrDir := t.TempDir()
	destDir := t.TempDir()

	importedRel := filepath.Join("Artist", "Album", "01-song.flac")
	importedPath := filepath.Join(rootDir, importedRel)
	writeTestFile(t, filepath.Join(lidarrDir, importedRel), "audio-data")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleteCalls.Add(1)
			w.WriteHeader(http.StatusOK)
			return
		}
		switch r.URL.Path {
		case "/api/v1/queue":
			n := polls.Add(1)
			if n <= 2 {
				// Transfer reached 100% (sizeleft=0), but Lidarr has not imported it yet.
				resp := LidarrQueue{
					TotalRecords: 1,
					Records: []LidarrQueueItem{{
						ID:       42,
						AlbumID:  10,
						Size:     1000,
						SizeLeft: 0,
						Status:   "completed",
					}},
				}
				_ = json.NewEncoder(w).Encode(resp)
				return
			}
			_ = json.NewEncoder(w).Encode(LidarrQueue{})
		case "/api/v1/history":
			if polls.Load() <= 2 {
				// No import record yet.
				_ = json.NewEncoder(w).Encode(LidarrHistory{})
				return
			}
			resp := LidarrHistory{
				TotalRecords: 1,
				Records: []LidarrRecord{{
					AlbumID: 10,
					TrackID: 101,
					Data:    Data{ImportedPath: importedPath},
					Track:   LidarrTrack{ID: 101, Title: "Song", AbsoluteTrackNumber: 1, MediumNumber: 1},
				}},
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	lidarr := NewLidarr(cfg.Lidarr{
		URL:       server.URL,
		Timeout:   5,
		MigrateDL: true,
		LidarrDir: lidarrDir,
	}, destDir)
	lidarr.RootFolder = RootFolder{Path: rootDir}

	track := &models.Track{
		ID:         "101",
		AlbumID:    "10",
		CleanTitle: "Song",
		MainArtist: "Artist",
		Album:      "Album",
	}
	lidarr.cacheAlbum(track)

	// Run monitor with a fast ticker by wrapping GetConf.
	fastMonitor := &fastLidarrMonitor{Lidarr: lidarr}
	client := &DownloadClient{Cfg: &cfg.DownloadConfig{}}

	done := make(chan error, 1)
	go func() { done <- client.MonitorDownloads([]*models.Track{track}, fastMonitor) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("MonitorDownloads() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("MonitorDownloads never returned")
	}

	if !track.Present {
		t.Fatal("track was not marked Present after Lidarr import history appeared")
	}
	if deleteCalls.Load() != 0 {
		t.Errorf("Lidarr DELETE called %d times, want 0 (must not delete unimported download)", deleteCalls.Load())
	}
	if _, err := os.Stat(filepath.Join(destDir, "01-song.flac")); err != nil {
		t.Errorf("migrated file missing from destination: %v", err)
	}
}

type fastLidarrMonitor struct {
	*Lidarr
}

func (f *fastLidarrMonitor) GetConf() (MonitorConfig, error) {
	c, err := f.Lidarr.GetConf()
	c.CheckInterval = time.Millisecond
	c.StallDuration = time.Hour
	c.MaxDuration = 24 * time.Hour
	return c, err
}

func TestLidarrCleanup_IgnoresEmptyQueueID(t *testing.T) {
	var called bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	lidarr := NewLidarr(cfg.Lidarr{URL: server.URL, Timeout: 5}, t.TempDir())
	if err := lidarr.Cleanup(models.Track{Present: false}, ""); err != nil {
		t.Fatalf("Cleanup() = %v, want nil", err)
	}
	if called {
		t.Error("Cleanup sent a DELETE request with an empty queueID")
	}
}

func TestLidarrGetDownloadStatus_ReturnsErrorOnQueueFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	lidarr := NewLidarr(cfg.Lidarr{URL: server.URL, Timeout: 5}, t.TempDir())
	track := &models.Track{ID: "101", AlbumID: "10", CleanTitle: "Song", MainArtist: "Artist", Album: "Album"}
	lidarr.cacheAlbum(track)

	if _, err := lidarr.GetDownloadStatus([]*models.Track{track}); err == nil {
		t.Fatal("GetDownloadStatus() = nil, want error when Lidarr queue endpoint fails")
	}
}

func TestLidarrMonitor_SurvivesTransientHistoryFailures(t *testing.T) {
	var historyCalls atomic.Int32

	rootDir := t.TempDir()
	lidarrDir := t.TempDir()
	destDir := t.TempDir()

	importedRel := filepath.Join("Artist", "Album", "01-song.flac")
	importedPath := filepath.Join(rootDir, importedRel)
	writeTestFile(t, filepath.Join(lidarrDir, importedRel), "audio-data")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/queue":
			// Album has already left the queue while history temporarily fails.
			_ = json.NewEncoder(w).Encode(LidarrQueue{})
		case "/api/v1/history":
			if historyCalls.Add(1) <= 3 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			resp := LidarrHistory{
				TotalRecords: 1,
				Records: []LidarrRecord{{
					AlbumID: 10,
					TrackID: 101,
					Data:    Data{ImportedPath: importedPath},
					Track:   LidarrTrack{ID: 101, Title: "Song", AbsoluteTrackNumber: 1, MediumNumber: 1},
				}},
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	lidarr := NewLidarr(cfg.Lidarr{
		URL:       server.URL,
		Timeout:   5,
		MigrateDL: true,
		LidarrDir: lidarrDir,
	}, destDir)
	lidarr.RootFolder = RootFolder{Path: rootDir}

	track := &models.Track{
		ID:         "101",
		AlbumID:    "10",
		CleanTitle: "Song",
		MainArtist: "Artist",
		Album:      "Album",
	}
	lidarr.cacheAlbum(track)

	fastMonitor := &fastLidarrMonitor{Lidarr: lidarr}
	client := &DownloadClient{Cfg: &cfg.DownloadConfig{}}

	done := make(chan error, 1)
	go func() { done <- client.MonitorDownloads([]*models.Track{track}, fastMonitor) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("MonitorDownloads() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("MonitorDownloads never returned")
	}

	if !track.Present {
		t.Fatal("track was silently dropped after transient history API failures")
	}
	if historyCalls.Load() < 4 {
		t.Errorf("historyCalls = %d, want at least 4 (3 failures + 1 success)", historyCalls.Load())
	}
}
