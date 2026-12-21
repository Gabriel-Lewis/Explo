package downloader

import (
	"strings"
	"testing"
)

// Album mode must not fetch a second copy of an album the library already has:
// only the missing track is wanted, for every such track on the album.
func TestAlbumMode_OwnedAlbumDownloadsOnlyTheTrack(t *testing.T) {
	fake, client := newFakeSlskd(t, func(string) SearchResults { return rioCatalog("Rio") })
	client.Cfg.DownloadAttempts = 1

	for i, title := range []string{"Save a Prayer", "Rio"} {
		track := rioTrack(title)
		track.AlbumOwned = true
		runTracks(client, track)

		if got, want := fake.searches[len(fake.searches)-1], title+" - Duran Duran"; got != want {
			t.Errorf("search = %q, want %q", got, want)
		}
		if len(fake.queued) != i+1 || len(fake.queued[i]) != 1 {
			t.Fatalf("queued %v, want one file per track", fake.queued)
		}
		if !strings.Contains(track.File, title) || len(track.AlbumFiles) != 0 {
			t.Errorf("File = %q with %d siblings, want only %s", track.File, len(track.AlbumFiles), title)
		}
	}
}
