package client

import (
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"

	"explo/src/models"
	"explo/src/util"
)

// ownedAlbumChecker is an optional capability for clients that can tell when a
// missing track belongs to an album the library already has. Without it, album
// mode downloads such an album a second time to get the one track.
type ownedAlbumChecker interface {
	CheckOwnedAlbum(track *models.Track) error
}

// editionTailRe matches a trailing edition note. Only notes that leave the
// album the same album are listed: "(Taylor's Version)" or "(Live)" name a
// different recording and must not match.
var editionTailRe = regexp.MustCompile(`(?i)\s*[\(\[][^\)\]]*\b(deluxe|expanded|edition|anniversary|remaster(ed)?|bonus|reissue)\b[^\)\]]*[\)\]]\s*$`)

// albumTitleKey reduces an album title to what its editions have in common.
func albumTitleKey(title string) string {
	return util.NormalizeTitle(editionTailRe.ReplaceAllString(title, ""))
}

// ownsAlbum reports whether have tracks are enough to call an album owned. A
// stray song or two is not: the rest of that album is still worth fetching.
func ownsAlbum(have int, track *models.Track) bool {
	total := track.CanonicalTrackTotal
	if total == 0 {
		total = track.TrackTotal
	}
	if total == 0 {
		return have > 2
	}
	return have*2 >= total
}

// sameSong reports whether an album's track is the one wanted. The album is
// already known to match, so the title decides, and the length tells apart
// versions that share it.
func sameSong(track *models.Track, title string, durationMs int) bool {
	want := util.NormalizeTitle(track.CleanTitle)
	if want == "" || want != util.NormalizeTitle(title) {
		return false
	}
	return track.Duration == 0 || durationMs == 0 || util.Abs(track.Duration-durationMs) <= 30_000
}

// plexItems is the part of a Plex listing shared by albums and tracks.
type plexItems struct {
	MediaContainer struct {
		Metadata []SongMetadata `json:"Metadata"`
	} `json:"MediaContainer"`
}

func (c *Plex) listItems(params string) ([]SongMetadata, error) {
	headers := c.Cfg.Creds.Headers
	if c.AdminClient != nil {
		headers = c.AdminClient.Cfg.Creds.Headers
	}
	body, err := c.HttpClient.MakeRequest("GET", c.Cfg.URL+params, nil, headers)
	if err != nil {
		return nil, err
	}
	var items plexItems
	if err := util.ParseResp(body, &items); err != nil {
		return nil, err
	}
	return items.MediaContainer.Metadata, nil
}

// CheckOwnedAlbum looks the track's album up in the library. It marks the track
// present if the album contains it, which the track search can miss when a
// common title returns more results than it reads, and otherwise records
// whether the album is there without it.
func (c *Plex) CheckOwnedAlbum(track *models.Track) error {
	wanted := albumTitleKey(track.Album)
	if wanted == "" || track.MainArtist == "" {
		return nil
	}

	albums, err := c.listItems(fmt.Sprintf("/library/sections/%s/all?type=9&artist.title=%s",
		c.LibraryID, url.QueryEscape(track.MainArtist)))
	if err != nil {
		return fmt.Errorf("couldn't list albums by %s: %w", track.MainArtist, err)
	}

	// One album can be split over several entries, so they are counted together.
	have := 0
	for _, album := range albums {
		if !strings.EqualFold(album.ParentTitle, track.MainArtist) || albumTitleKey(album.Title) != wanted {
			continue
		}
		songs, err := c.listItems(fmt.Sprintf("/library/metadata/%s/children", album.RatingKey))
		if err != nil {
			return fmt.Errorf("couldn't list tracks of %s: %w", album.Title, err)
		}
		for _, song := range songs {
			if sameSong(track, song.Title, song.Duration) {
				track.ID = song.Key
				track.Present = true
				slog.Debug("found track inside its album", "track", track.CleanTitle, "album", album.Title)
				return nil
			}
		}
		have += len(songs)
	}

	if ownsAlbum(have, track) {
		track.AlbumOwned = true
		slog.Info("album is already in the library, only the missing track is needed",
			"track", track.CleanTitle, "album", track.Album, "albumTracks", have)
	}
	return nil
}
