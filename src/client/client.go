package client

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"
	"strings"

	"explo/src/config"
	"explo/src/models"
	"explo/src/util"
)

type SearchResult struct {
	ID string
	Title string
	Album string
	Artist string
	Artists []string
	Path string
	Duration int // seconds
	MBID string
	Score int
}

// normalized track data for matching
type NormalisedTrack struct {
	CleanTitle string
	MainArtist string
	Album string
	File string
	Duration int
	MBTrackID string
	MBReleaseTrackID string
}

// Client manages interactions with the selected music system
type Client struct {
	System string
	Cfg    *config.ClientConfig
	API    APIClient
}

type APIClient interface {
	GetLibrary() error
	GetAuth() error
	AddHeader() error
	AddLibrary() error
	SearchSongs([]*models.Track) error
	RefreshLibrary() error
	CheckRefreshState() bool
	CreatePlaylist([]*models.Track) error
	SearchPlaylist() error
	UpdatePlaylist() error
	DeletePlaylist() error
}

// playlistIDAccessor lets Client inspect and restore a backend's active
// playlist ID during safe replacement so the previous playlist is only deleted
// after the replacement is created and updated.
type playlistIDAccessor interface {
	PlaylistID() string
	SetPlaylistID(string)
}

// uploadPlaylistArtwork POSTs raw image bytes to a music app's artwork endpoint.
// Plex, Jellyfin, and Emby all accept the same format — POST + Content-Type: image/jpeg + raw body.
// The only per-client difference is the URL path, which each caller builds before invoking.
func uploadPlaylistArtwork(hc *util.HttpClient, endpoint, localPath string, headers map[string]string) error {
	data, err := os.ReadFile(localPath)
	if err != nil {
		return fmt.Errorf("read artwork: %w", err)
	}
	req, err := http.NewRequest("POST", endpoint, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "image/jpeg")
	req.ContentLength = int64(len(data))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Client.Do(req)
	if err != nil {
		return fmt.Errorf("post: %w", err)
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			slog.Warn("artwork upload: response body close failed", "err", cerr.Error())
		}
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("upload artwork: status %d, body: %s", resp.StatusCode, string(body))
	}
	return nil
}

// ArtworkUploader is an optional capability for clients that support setting
// playlist artwork. Use a type assertion: if u, ok := c.API.(client.ArtworkUploader); ok {...}.
type ArtworkUploader interface {
	SetPlaylistArtwork(localPath string) error
}

// NewClient initializes a client and sets up authentication
func NewClient(cfg *config.Config) (*Client, error) {
	c := &Client{
		System: cfg.System,
		Cfg:    &cfg.ClientCfg,
	}
	// Create http client with timeout
	httpClient := util.NewHttp(util.HttpClientConfig{
		Timeout: cfg.ClientCfg.HTTPTimeout,
	})

	switch c.System {

	case "emby":
		c.API = NewEmby(cfg.ClientCfg, httpClient)

	case "jellyfin":
		c.API = NewJellyfin(cfg.ClientCfg, httpClient)

	case "mpd":
		c.API = NewMPD(cfg.ClientCfg)

	case "plex":
		c.API = NewPlex(cfg.ClientCfg, httpClient)

	case "subsonic":
		c.API = NewSubsonic(cfg.ClientCfg, httpClient)

	default:
		return nil, fmt.Errorf("unknown system: %s. Use a supported system (emby, jellyfin, mpd, plex, or subsonic)", c.System)
	}

	if err := c.systemSetup(); err != nil { // Run setup automatically
		return nil, fmt.Errorf("setup failed: %w", err)
	}

	return c, nil
}

// TriggerRefresh Runs a trigger to refresh the users app music library
// Useful for one-shot operations
func TriggerRefresh(cfg *config.Config) error {
	c, err := NewClient(cfg)
	if err != nil {
		return fmt.Errorf("client setup: %w", err)
	}
	return c.API.RefreshLibrary()
}

// systemSetup checks needed credentials and initializes the selected system
func (c *Client) systemSetup() error {
	switch c.System {
	case "subsonic":
		if c.Cfg.Creds.User == "" || c.Cfg.Creds.Password == "" {
			return fmt.Errorf("Subsonic USER and PASSWORD are required")
		}
		return c.API.GetAuth()

	case "jellyfin":
		if c.Cfg.Creds.APIKey == "" && c.Cfg.AdminCreds.APIKey == "" {
			return fmt.Errorf("Jellyfin API_KEY or ADMIN_API_KEY is required")
		}
		if c.Cfg.Creds.User == "" {
			slog.Warn("It is recommended to set SYSTEM_USERNAME for Jellyfin")
		}
		if err := c.API.AddHeader(); err != nil {
			return err
		}
		return c.API.GetLibrary()

	case "mpd":
		if c.Cfg.PlaylistDir == "" {
			return fmt.Errorf("MPD PLAYLIST_DIR is required")
		}
		return nil

	case "plex":
		if (c.Cfg.Creds.User == "" || c.Cfg.Creds.Password == "") && c.Cfg.Creds.APIKey == "" {
			return fmt.Errorf("Plex USER/PASSWORD or API_KEY is required")
		}
		if err := c.API.AddHeader(); err != nil {
			return err
		}

		if c.Cfg.Creds.APIKey == "" {
			if err := c.API.GetAuth(); err != nil {
				return err
			}
		}

		if err := c.API.AddHeader(); err != nil {
			return err
		}
		return c.API.GetLibrary()

	case "emby":
		if c.Cfg.Creds.APIKey == "" {
			return fmt.Errorf("Emby API_KEY is required")
		}
		if err := c.API.AddHeader(); err != nil {
			return err
		}
		return c.API.GetLibrary()

	default:
		return fmt.Errorf("unknown system: %s. Use a supported system (emby, jellyfin, mpd, plex, or subsonic)", c.System)
	}
}

func (c *Client) CheckTracks(tracks []*models.Track) error {
	if err := c.API.SearchSongs(tracks); err != nil {
		return fmt.Errorf("SearchSongs failed: %s", err.Error())
	}

	checker, ok := c.API.(ownedAlbumChecker)
	if !ok {
		return nil
	}
	for _, track := range tracks {
		if track.Present {
			continue
		}
		// Not knowing only costs a larger download, so it doesn't fail the run.
		if err := checker.CheckOwnedAlbum(track); err != nil {
			slog.Warn("couldn't check whether the album is already in the library", "context", err.Error())
		}
	}
	return nil
}

func (c *Client) CreatePlaylist(tracks []*models.Track) error {
	return c.createPlaylist(tracks, false)
}

// ReplacePlaylist refreshes the library, matches tracks, creates and updates
// the replacement playlist, and only then deletes the previous playlist with
// the same name. If any step before deletion fails, the previous playlist is
// left intact.
func (c *Client) ReplacePlaylist(tracks []*models.Track) error {
	return c.createPlaylist(tracks, true)
}

func (c *Client) createPlaylist(tracks []*models.Track, replace bool) error {
	if c.System == "" {
		return fmt.Errorf("could not get music system")
	}

	if err := c.API.RefreshLibrary(); err != nil {
		return fmt.Errorf("[%s] failed to schedule a library scan: %s", c.System, err.Error())
	}
	slog.Info("Refreshing library...", "system", c.System)
	if !c.API.CheckRefreshState() {
		slog.Debug("could not check library refresh state, either the client doesn't support it or threw an error")
		slog.Debug("falling back on SLEEP env variable")
		time.Sleep(time.Duration(c.Cfg.Sleep) * time.Minute)
	}

	if err := c.API.SearchSongs(tracks); err != nil { // search newly added songs
		slog.Warn("SearchSongs failed", "context", err)
	}

	var oldID string
	var lookupSucceeded bool
	acc, hasAccessor := c.API.(playlistIDAccessor)
	if replace && hasAccessor {
		if err := c.API.SearchPlaylist(); err != nil {
			slog.Warn("SearchPlaylist failed", "system", c.System, "err", err)
		} else {
			lookupSucceeded = true
			oldID = acc.PlaylistID()
		}
		acc.SetPlaylistID("")
	}

	if err := c.API.CreatePlaylist(tracks); err != nil {
		if hasAccessor && oldID != "" {
			acc.SetPlaylistID(oldID)
		}
		return fmt.Errorf("[%s] failed to create playlist: %s", c.System, err.Error())
	}

	var newID string
	if hasAccessor {
		newID = acc.PlaylistID()
	}

	if err := c.API.UpdatePlaylist(); err != nil {
		updateErr := fmt.Errorf("[%s] failed to update playlist: %w", c.System, err)
		if lookupSucceeded && newID != oldID {
			// Only the distinct replacement is disposable. Restore the active
			// ID even if the server refuses to remove the failed replacement.
			var deleteErr error
			if newID != "" {
				deleteErr = c.API.DeletePlaylist()
			}
			acc.SetPlaylistID(oldID)
			if deleteErr != nil {
				return fmt.Errorf("%w (failed to remove replacement %q: %w)", updateErr, newID, deleteErr)
			}
		}
		return updateErr
	}

	if replace && hasAccessor && oldID != "" && oldID != newID {
		acc.SetPlaylistID(oldID)
		if err := c.API.DeletePlaylist(); err != nil {
			slog.Warn("failed to delete previous playlist after replacement",
				"system", c.System, "oldID", oldID, "err", err, "notify", true)
		}
		acc.SetPlaylistID(newID)
	}
	return nil
}

func (c *Client) DeletePlaylist() error {
	if err := c.API.SearchPlaylist(); err != nil {
		return fmt.Errorf("SearchPlaylist failed: %v", err)
	}
	if err := c.API.DeletePlaylist(); err != nil {
		return fmt.Errorf("[%s] failed to delete playlist: %s", c.System, err.Error())
	}
	return nil
}

func BestMatch(track *models.Track, results []SearchResult, minScore int) (SearchResult, bool) {
	bestScore := -1
	var best SearchResult
	nmTrack := NormalisedTrack{
		CleanTitle: util.NormalizeTitle(track.CleanTitle),
		MainArtist: track.MainArtist,
		Album: track.Album,
		File: filepath.Base(track.File),
		Duration: track.Duration,
		MBTrackID: track.MusicBrainzTrackID,
		MBReleaseTrackID: track.MusicBrainzReleaseTrackID}

	for _, r := range results {
		score := rankResult(nmTrack, r)
		if score > bestScore {
			bestScore = score
			best = r
		}
		if bestScore == definitiveMatchScore {
			break
		}
	}
	if bestScore < minScore {
    	return SearchResult{}, false
	}
	best.Score = bestScore
	return best, true
}

const definitiveMatchScore = 1000
func rankResult(track NormalisedTrack, r SearchResult) int {
	score := 0

	resultTitle := util.NormalizeTitle(r.Title)

	if (track.MBTrackID != "" && r.MBID == track.MBTrackID) || (track.MBReleaseTrackID != "" && r.MBID == track.MBReleaseTrackID) {
		return definitiveMatchScore // definitive match
	}
	if track.CleanTitle == resultTitle {
		score += 45
	} else if len(track.CleanTitle) > 3 && (strings.Contains(resultTitle, track.CleanTitle) || strings.Contains(track.CleanTitle, resultTitle)) {
		score += 25
	}
	if strings.EqualFold(track.Album, r.Album) {
		score += 20
	} else if util.ContainsFold(track.Album, r.Album) || util.ContainsFold(r.Album, track.Album) {
		score += 15
	}
	if strings.EqualFold(track.MainArtist, r.Artist) || (len(r.Artists) > 0 && strings.EqualFold(r.Artists[0], track.MainArtist)) {
		score += 30
	} else if (util.ContainsFold(track.MainArtist, r.Artist) || util.ContainsFold(r.Artist, track.MainArtist)) || (len(r.Artists) > 0 && util.ContainsFold(r.Artists[0], track.MainArtist)) {
		score += 15
	}

	resultFile := filepath.Base(r.Path)

	if track.File != "" && strings.EqualFold(track.File, resultFile) {
		score += 50
	}
	durationSet := track.Duration != 0 && r.Duration != 0
	if durationSet {
		durationDiff := util.Abs(r.Duration-track.Duration/1000)
		switch {
		case durationDiff < 3:
			score += 10
		case durationDiff < 10:
			score += 5
		case durationDiff > 30:
			score -= 10
		}
}
	return score
}

// PlaylistSharer is an optional capability for clients that can put a copy of
// a playlist into other users' accounts.
type PlaylistSharer interface {
	SharePlaylist(tracks []*models.Track, owner string, users []string) error
}

// SharePlaylist copies the playlist to every user on Cfg.ShareWith. It is a
// no-op when the list is empty or the backend cannot share.
func (c *Client) SharePlaylist(tracks []*models.Track) error {
	if len(c.Cfg.ShareWith) == 0 {
		return nil
	}
	sharer, ok := c.API.(PlaylistSharer)
	if !ok {
		slog.Warn("playlist sharing is not supported by this system; skipping", "system", c.System)
		return nil
	}
	return sharer.SharePlaylist(tracks, c.Cfg.OwnerName, c.Cfg.ShareWith)
}
