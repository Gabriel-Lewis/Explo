package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"explo/src/models"
	"explo/src/util"
)

type ownedAlbum struct {
	key, artist, title string
	tracks             []string
}

// ownedAlbumPlex fakes a library whose track search finds nothing, which is
// what happens when a common title is crowded out of the first 20 results.
func ownedAlbumPlex(t *testing.T, albums ...ownedAlbum) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		items := []map[string]any{}
		switch {
		case r.URL.Path == "/library/sections/2/all" && r.URL.Query().Get("type") == "9":
			for _, a := range albums {
				if strings.Contains(a.artist, r.URL.Query().Get("artist.title")) {
					items = append(items, map[string]any{"ratingKey": a.key, "type": "album", "title": a.title, "parentTitle": a.artist})
				}
			}
		case strings.HasSuffix(r.URL.Path, "/children"):
			for _, a := range albums {
				if r.URL.Path != "/library/metadata/"+a.key+"/children" {
					continue
				}
				for _, title := range a.tracks {
					items = append(items, map[string]any{"key": "/library/metadata/" + a.key + "-" + title, "type": "track", "title": title, "duration": 200000})
				}
			}
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{"Metadata": items}}); err != nil {
			t.Errorf("fake server failed to write response: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	plex := NewPlex(testConfig(server.URL, ""), util.NewHttp(util.HttpClientConfig{Timeout: 5}))
	plex.LibraryID = "2"
	return &Client{System: "plex", Cfg: &plex.Cfg, API: plex}
}

func adamsApple() ownedAlbum {
	return ownedAlbum{"7", "Wayne Shorter", "Adam’s Apple", []string{"Adam’s Apple", "El gaucho", "Footprints", "Teru"}}
}

func shorterTrack(title, album string) *models.Track {
	return &models.Track{CleanTitle: title, MainArtist: "Wayne Shorter", Album: album, TrackTotal: 6}
}

func check(t *testing.T, c *Client, track *models.Track) {
	t.Helper()
	if err := c.CheckTracks([]*models.Track{track}); err != nil {
		t.Fatalf("CheckTracks() = %v", err)
	}
}

func TestCheckTracks_MarksAlbumOwnedWhenOnlyTheTrackIsMissing(t *testing.T) {
	for _, album := range []string{"Adam's Apple", "Adam’s Apple (Deluxe Edition)", "Adam's Apple [2013 Remastered]"} {
		track := shorterTrack("The Collector", album)
		check(t, ownedAlbumPlex(t, adamsApple()), track)
		if !track.AlbumOwned || track.Present {
			t.Errorf("%s: AlbumOwned = %v, Present = %v, want true, false", album, track.AlbumOwned, track.Present)
		}
	}
}

// The track search can miss a track the library has; its album cannot.
func TestCheckTracks_FindsTrackInsideOwnedAlbum(t *testing.T) {
	track := shorterTrack("Footprints", "Adam's Apple")
	track.Duration = 203000
	check(t, ownedAlbumPlex(t, adamsApple()), track)
	if !track.Present || track.ID != "/library/metadata/7-Footprints" {
		t.Errorf("Present = %v, ID = %q, want the album's own track", track.Present, track.ID)
	}
}

// Same title, very different length: another version, so still missing.
func TestCheckTracks_OtherVersionInOwnedAlbumIsNotTheTrack(t *testing.T) {
	track := shorterTrack("Footprints", "Adam's Apple")
	track.Duration = 500000
	check(t, ownedAlbumPlex(t, adamsApple()), track)
	if track.Present || !track.AlbumOwned {
		t.Errorf("Present = %v, AlbumOwned = %v, want false, true", track.Present, track.AlbumOwned)
	}
}

func TestCheckTracks_AlbumNotOwned(t *testing.T) {
	stray := adamsApple()
	stray.tracks = stray.tracks[:2]
	otherArtist := adamsApple()
	otherArtist.artist = "Wayne Shorter Tribute Band"
	rerecording := adamsApple()
	rerecording.title = "Adam's Apple (Wayne's Version)"

	for name, album := range map[string]ownedAlbum{
		"only a couple of stray tracks": stray,
		"different artist":              otherArtist,
		"re-recording":                  rerecording,
	} {
		t.Run(name, func(t *testing.T) {
			track := shorterTrack("The Collector", "Adam's Apple")
			check(t, ownedAlbumPlex(t, album), track)
			if track.AlbumOwned {
				t.Error("AlbumOwned = true, want the whole album to be downloaded")
			}
		})
	}
}

// A split album is several Plex entries that only together make up the album.
func TestCheckTracks_CountsSplitAlbumTogether(t *testing.T) {
	a, b := adamsApple(), adamsApple()
	a.tracks, b.key, b.tracks = a.tracks[:2], "8", b.tracks[2:]
	track := shorterTrack("The Collector", "Adam's Apple")
	check(t, ownedAlbumPlex(t, a, b), track)
	if !track.AlbumOwned {
		t.Error("AlbumOwned = false, want true for an album split over two entries")
	}
}
