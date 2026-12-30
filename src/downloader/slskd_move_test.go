package downloader

import (
	"os"
	"path/filepath"
	"testing"

	"explo/src/config"
	"explo/src/models"
)

func TestSlskdMoveDownload_RenameTrackUsesOriginalSourcePath(t *testing.T) {
	srcDir := t.TempDir()
	destDir := t.TempDir()

	origPath := filepath.Join(srcDir, "release", "01 - Original Peer Name.flac")
	writeTestFile(t, origPath, "flac-bytes")

	s := NewSlskd(config.Slskd{RenameTrack: true}, destDir)
	track := &models.Track{
		CleanTitle: "Song Title",
		MainArtist: "Some Artist",
		Album:      "Some Album",
		File:       "01 - Original Peer Name.flac",
	}

	landedIn, err := s.MoveDownload(srcDir, destDir, "release", track)
	if err != nil {
		t.Fatalf("MoveDownload() = %v, want nil", err)
	}
	if landedIn != destDir {
		t.Errorf("landedIn = %q, want %q", landedIn, destDir)
	}

	wantName := "Song_Title-Some_Artist.flac"
	if track.File != wantName {
		t.Errorf("track.File = %q, want %q", track.File, wantName)
	}
	if got := readTestFile(t, filepath.Join(destDir, wantName)); got != "flac-bytes" {
		t.Errorf("moved file content = %q, want flac-bytes", got)
	}
	if _, err := os.Stat(origPath); !os.IsNotExist(err) {
		t.Errorf("original source file still exists: %v", err)
	}
}

func TestSlskdMoveDownload_RenameTrackWithPathTemplate(t *testing.T) {
	srcDir := t.TempDir()
	destDir := t.TempDir()

	origPath := filepath.Join(srcDir, "release", "raw-track.mp3")
	writeTestFile(t, origPath, "mp3-bytes")

	s := NewSlskd(config.Slskd{
		RenameTrack:  true,
		PathTemplate: "{{Artist}}/{{Album}}/{{File}}",
	}, destDir)
	track := &models.Track{
		CleanTitle: "Track One",
		MainArtist: "Artist Name",
		Album:      "Album Name",
		File:       "raw-track.mp3",
	}

	landedIn, err := s.MoveDownload(srcDir, destDir, "release", track)
	if err != nil {
		t.Fatalf("MoveDownload() = %v, want nil", err)
	}

	wantDir := filepath.Join(destDir, "Artist Name", "Album Name")
	if landedIn != wantDir {
		t.Errorf("landedIn = %q, want %q", landedIn, wantDir)
	}
	if got := readTestFile(t, filepath.Join(wantDir, "Track_One-Artist_Name.mp3")); got != "mp3-bytes" {
		t.Errorf("moved file content = %q, want mp3-bytes", got)
	}
}
