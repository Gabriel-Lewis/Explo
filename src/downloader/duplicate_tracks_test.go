package downloader

import (
	"strings"
	"testing"

	"explo/src/models"
)

// soGoodNames is the folder that put every track of Zara Larsson's "So Good" in
// the library two or three times: a 15-track and an 18-track rip merged into
// one directory, with the clashing names given a copy suffix.
var soGoodNames = []string{
	"01 What They Say 1.mp3", "01 What They Say.mp3",
	"02 Lush Life 1.mp3", "02 Lush Life.mp3",
	"03 I Would Like 1.mp3", "03 I Would Like.mp3",
	"04 So Good (Feat. Ty Dolla $ign).mp3", "04 So Good.mp3",
	"05 TG4M 1.mp3", "05 TG4M.mp3",
	"06 Only You 1.mp3", "06 Only You.mp3",
	"07 Never Forget You 1.mp3", "07 Never Forget You 2.mp3", "07 Never Forget You.mp3",
	"08 Sundown (Feat. WizKid).mp3", "08 Sundown.mp3",
	"09 Don't Let Me Be Yours 1.mp3", "09 Don't Let Me Be Yours.mp3",
	"10 Make That Money Girl 1.mp3", "10 Make That Money Girl.mp3",
	"11 Ain't My Fault 1.mp3", "11 Ain't My Fault.mp3",
	"12 One Mississippi 1.mp3", "12 One Mississippi.mp3",
	"13 Funeral 1.mp3", "13 Funeral.mp3",
	"14 I Can't Fall In Love Without You 1.mp3", "14 I Can't Fall In Love Without You.mp3",
	"15 Symphony (Feat. Zara Larsson) 1.mp3", "15 Symphony (Feat. Zara Larsson).mp3", "15 Symphony.mp3",
	"16 Ain't My Fault (J HUS & FRED VIP.mp3",
	"17 I Would Like (Gorgon City Remix).mp3",
	"18 This One's For You (Feat. Zara La 1.mp3", "18 This One's For You (Feat. Zara La.mp3",
}

func soGoodTrack() models.Track {
	return models.Track{
		CleanTitle: "Lush Life", Title: "Lush Life",
		Artist: "Zara Larsson", MainArtist: "Zara Larsson", Album: "So Good",
		Duration: 200_000,
	}
}

func soGoodPeer() peer {
	return peer{"dupes", `@@x\#To Sort\Zara Larsson\So Good`, soGoodNames}
}

func assertOnePerPosition(t *testing.T, files []File, want int) {
	t.Helper()
	if len(files) != want {
		t.Errorf("got %d files, want %d", len(files), want)
	}
	seen := map[int]string{}
	for _, f := range files {
		n := parseNumbering(f.Name)
		if prev, ok := seen[n.track]; ok {
			t.Errorf("track %d queued twice: %q and %q", n.track, prev, f.Name)
		}
		seen[n.track] = f.Name
	}
}

func TestCollectAlbumFiles_QueuesEachTrackOnce(t *testing.T) {
	files, err := albumClient(t, nil).CollectAlbumFiles(soGoodTrack(), albumResults(soGoodPeer()))
	if err != nil {
		t.Fatal(err)
	}
	assertOnePerPosition(t, files, 18)
	if !strings.Contains(files[0].Name, "Lush Life") {
		t.Errorf("files[0] = %q, want the recommended track first", files[0].Name)
	}
}

// With the numbering no longer repeating, the bonus-track trim can work again.
func TestCollectAlbumFiles_TrimsAFolderOnceItsCopiesAreGone(t *testing.T) {
	track := soGoodTrack()
	track.TrackTotal, track.DiscTotal, track.CanonicalTrackTotal, track.CanonicalDiscTotal = 18, 1, 15, 1
	files, err := originalClient(t, true).CollectAlbumFiles(track, albumResults(soGoodPeer()))
	if err != nil {
		t.Fatal(err)
	}
	assertOnePerPosition(t, files, 15)
}

// Copies must not count as completeness: a clean, fuller folder wins.
func TestCollectAlbumFiles_CopiesDoNotRaiseTheScore(t *testing.T) {
	clean := peer{user: "clean", dir: `@@y\Zara Larsson\So Good`}
	for _, name := range soGoodNames {
		if !strings.HasSuffix(name, " 1.mp3") && !strings.HasSuffix(name, " 2.mp3") &&
			name != "04 So Good.mp3" && name != "08 Sundown.mp3" && name != "15 Symphony.mp3" {
			clean.names = append(clean.names, name)
		}
	}
	clean.names = append(clean.names, "18 This One's For You.mp3", "19 Extra.mp3")

	files, err := albumClient(t, nil).CollectAlbumFiles(soGoodTrack(), albumResults(soGoodPeer(), clean))
	if err != nil {
		t.Fatal(err)
	}
	if files[0].Username != "clean" {
		t.Errorf("selected %q, want the folder without copies", files[0].Username)
	}
}

func TestCollapseDuplicateTracks_LeavesDistinctTracksAlone(t *testing.T) {
	cases := map[string][]string{
		"numbered parts at their own positions": {"01 Bad Guy.flac", "02 Interlude 1.flac", "03 Interlude 2.flac"},
		"two discs sharing track numbers":       {"01 Bad Guy.flac", "01 Xanny.flac", "02 Ilomilo.flac", "02 Goodbye.flac"},
		"same title on different discs":         {"1-01 Bad Guy.flac", "2-01 Bad Guy.flac"},
		"a remix beside the original":           {"01 Bad Guy.flac", "01 Bad Guy (Remix).flac"},
		"parts sharing a position":              {"01 Bad Guy.flac", "02 Suite 1.flac", "02 Suite 2.flac"},
		"non-Latin titles":                      {"01 Bad Guy.flac", "02 夜.flac", "02 朝.flac"},
		"no track numbers":                      {"Bad Guy.flac", "Bad Guy 1.flac"},
		"titles that are only a number":         {"01 1.flac", "01 2.flac", "02 Bad Guy.flac"},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			dir := numberedDir("Bad Guy", files...)
			albumClient(t, nil).collapseDuplicateTracks(&dir)
			if len(dir.files) != len(files) {
				t.Errorf("kept %v, want all of %v", fileNames(dir), files)
			}
		})
	}
}

func TestCollapseDuplicateTracks_DifferentLengthsAreDifferentTracks(t *testing.T) {
	dir := numberedDir("Bad Guy", "01 Bad Guy.flac", "02 Suite.flac", "02 Suite 1.flac")
	dir.files[1].Length, dir.files[2].Length = 200, 320
	albumClient(t, nil).collapseDuplicateTracks(&dir)
	if len(dir.files) != 3 {
		t.Errorf("kept %v, want all three", fileNames(dir))
	}
}

// Keeping a copy the quality floor then strips would lose the track entirely.
func TestCollectAlbumFiles_KeepsTheCopyThatPassesQuality(t *testing.T) {
	results := albumResults(peer{"p", `@@x\Billie Eilish\When We All Fall Asleep`,
		[]string{"01 Bad Guy.mp3", "02 Xanny.mp3", "02 Xanny 1.mp3"}})
	results[0].Files[0].BitRate, results[0].Files[1].BitRate, results[0].Files[2].BitRate = 320, 128, 320

	files, err := albumClient(t, nil).CollectAlbumFiles(albumTrack(), results)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || !strings.HasSuffix(files[1].Name, "02 Xanny 1.mp3") {
		t.Errorf("got %v, want the 320 kbps copy of Xanny kept", files)
	}
}

func TestCollapseDuplicateTracks_KeepsAndReseatsThePrimary(t *testing.T) {
	dir := numberedDir("Bad Guy", "01 Xanny.flac", "01 Xanny 1.flac", "02 Bad Guy 1.flac", "02 Bad Guy.flac")
	want := dir.primary.Name
	albumClient(t, nil).collapseDuplicateTracks(&dir)
	if len(dir.files) != 2 || dir.primary != &dir.files[1] || dir.primary.Name != want {
		t.Errorf("files = %v, primary = %v, want the original primary re-seated", fileNames(dir), dir.primary)
	}
}
