package downloader

import (
	"cmp"
	"log/slog"
	"path"
	"regexp"
	"strings"
	"unicode"

	"explo/src/util"
)

// copySuffixPattern matches what file managers and taggers append when a name
// is already taken: "02 Lush Life 1", "02 Lush Life (1)".
var copySuffixPattern = regexp.MustCompile(`(?:\s*\([1-9]\)|\s[1-9])$`)

// featCreditPattern matches a guest credit, which one rip of a track carries
// and another omits. The bracketed form may be unclosed, since long filenames
// get truncated. Anything after the credit, such as "(Remix)", is left alone.
var featCreditPattern = regexp.MustCompile(`(?i)[(\[](?:feat|ft|featuring)\b[^)\]]*(?:[)\]]|$)|\s(?:feat\.|ft\.|featuring)\s[^(\[-]*`)

// copyLengthTolerance is how many seconds two rips of one track may differ by.
const copyLengthTolerance = 5

// trackNameKey reduces a filename to its number and title, so that rips which
// differ only in punctuation or a guest credit compare equal.
func trackNameKey(base string) string {
	base = featCreditPattern.ReplaceAllString(base, " ")
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, base)
}

// collapseDuplicateTracks keeps one file per track in a folder holding several
// copies of the same album. Left in, the copies are all downloaded, raise the
// folder's score as if it were more complete, and stop trimToOriginal, which
// refuses to act on repeated track numbers.
//
// Files are copies only if disc, track number and title all agree and their
// lengths, where known, are close. Anything less certain is kept: an extra
// file is a smaller loss than a missing track.
func (c Slskd) collapseDuplicateTracks(dir *peerDir) {
	type trackID struct {
		disc, track int
		name        string
	}

	ids := make([]trackID, len(dir.files))
	bases := make([]string, len(dir.files))
	present := make(map[trackID]bool, len(dir.files))
	for i, file := range dir.files {
		n := parseNumbering(file.Name)
		if !n.ok {
			continue
		}
		base := path.Base(normalizePeerPath(file.Name))
		bases[i] = strings.TrimSuffix(base, path.Ext(base))
		ids[i] = trackID{n.disc, n.track, trackNameKey(bases[i])}
		present[ids[i]] = true
	}

	// A trailing number is a copy suffix only when the name without it is there
	// too. Otherwise it may be part of the title, as in "Interlude 2".
	for i := range ids {
		if bases[i] == "" {
			continue
		}
		plain := ids[i]
		plain.name = trackNameKey(copySuffixPattern.ReplaceAllString(bases[i], ""))
		if present[plain] {
			ids[i] = plain
		}
	}

	var primaryName string
	if dir.primary != nil {
		primaryName = dir.primary.Name
	}

	kept := make([]File, 0, len(dir.files))
	keptIDs := make([]trackID, 0, len(dir.files))
	for i, file := range dir.files {
		at := -1
		if bases[i] != "" {
			for j := range kept {
				if keptIDs[j] == ids[i] && similarLength(kept[j], file) {
					at = j
					break
				}
			}
		}
		if at < 0 {
			kept = append(kept, file)
			keptIDs = append(keptIDs, ids[i])
			continue
		}
		if kept[at].Name != primaryName && (file.Name == primaryName || c.betterCopy(file, kept[at])) {
			kept[at] = file
		}
	}
	if len(kept) == len(dir.files) {
		return
	}

	slog.Info("dropped duplicate copies from release",
		"dir", dir.dir, "from", len(dir.files), "to", len(kept))

	// dir.primary points into the old backing array, so it has to be re-seated.
	dir.files = kept
	dir.primary = nil
	for i := range dir.files {
		if dir.files[i].Name == primaryName {
			dir.primary = &dir.files[i]
			break
		}
	}
}

func similarLength(a, b File) bool {
	return a.Length <= 0 || b.Length <= 0 || util.Abs(a.Length-b.Length) <= copyLengthTolerance
}

// betterCopy reports whether a should replace b. Passing the quality range
// comes first: a kept copy that is filtered out later would lose the track.
func (c Slskd) betterCopy(a, b File) bool {
	if okA, okB := c.withinQualityRange(a), c.withinQualityRange(b); okA != okB {
		return okA
	}
	return cmp.Or(
		c.compareFiles(a, b, normalisePreference(c.Cfg.SizePreference)),
		cmp.Compare(len(a.Name), len(b.Name)),
	) < 0
}
