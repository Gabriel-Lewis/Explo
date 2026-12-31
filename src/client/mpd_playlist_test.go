package client

import (
	"os"
	"path/filepath"
	"testing"

	"explo/src/models"
)

// BUG-16: the .m3u was opened with O_APPEND and the handle never
// closed, so every re-run doubled the playlist.
func TestMPDCreatePlaylist_ReRunDoesNotDuplicate(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig("", "")
	cfg.PlaylistDir = dir + string(os.PathSeparator)
	cfg.PlaylistName = "weekly"
	mpd := NewMPD(cfg)

	tracks := []*models.Track{
		{File: "a.flac", Present: true},
		{File: "b.flac", Present: true},
		{File: "missing.flac", Present: false},
	}

	for i := 0; i < 2; i++ {
		if err := mpd.CreatePlaylist(tracks); err != nil {
			t.Fatalf("CreatePlaylist run %d: %v", i, err)
		}
	}

	data, err := os.ReadFile(filepath.Join(dir, "weekly.m3u"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "a.flac\nb.flac\n" {
		t.Errorf("playlist = %q, want each present track exactly once", data)
	}
}

func TestMPDCreatePlaylist_PreservesExistingWhenNoTracksPresent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "weekly.m3u")
	if err := os.WriteFile(path, []byte("old.flac\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig("", "")
	cfg.PlaylistDir = dir + string(os.PathSeparator)
	cfg.PlaylistName = "weekly"
	mpd := NewMPD(cfg)

	if err := mpd.CreatePlaylist([]*models.Track{{File: "missing.flac", Present: false}}); err == nil {
		t.Fatal("CreatePlaylist() = nil, want error when no tracks are present")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "old.flac\n" {
		t.Errorf("existing playlist was clobbered: got %q, want %q", data, "old.flac\n")
	}
}

func TestMPDCreatePlaylist_PreservesPermissions(t *testing.T) {
	for _, mode := range []os.FileMode{0o644, 0o640, 0o600} {
		t.Run(mode.String(), func(t *testing.T) {
			cfg := testConfig("", "")
			cfg.PlaylistDir = t.TempDir() + string(os.PathSeparator)
			cfg.PlaylistName = "weekly"
			path := filepath.Join(cfg.PlaylistDir, "weekly.m3u")
			if err := os.WriteFile(path, []byte("old.flac\n"), mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			if err := NewMPD(cfg).CreatePlaylist([]*models.Track{{File: "new.flac", Present: true}}); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != mode {
				t.Errorf("playlist permissions = %o, want %o", got, mode)
			}
		})
	}
}
