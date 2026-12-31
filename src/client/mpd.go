package client

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"log/slog"

	"explo/src/config"
	"explo/src/models"
)

type MPD struct {
	Cfg config.ClientConfig
}

func NewMPD(cfg config.ClientConfig) *MPD {
	return &MPD{Cfg: cfg}
}

func (c *MPD) GetLibrary() error {
	return nil
}

func (c *MPD) GetAuth() error {
	return nil
}

func (c *MPD) AddHeader() error {
	return nil
}

func (c *MPD) AddLibrary() error {
	return nil
}

func (c *MPD) SearchSongs(tracks []*models.Track) error {
	for i := range tracks {
		if tracks[i].File == "" {
			continue
		}
	
		if c.Cfg.DownloadDir != "" {
			fullName := tracks[i].File
			if fullPath, err := c.findTrack(fullName, c.Cfg.DownloadDir); err == nil {
				tracks[i].File = fullPath
				tracks[i].Present = true
				continue
			} else {
				fmt.Printf("Track not found in DownloadDir: %s\n", fullName)
			}
		}
	}
	return nil
}

func (c *MPD) RefreshLibrary() error {
	return nil
}

func (c *MPD) CheckRefreshState() bool {
	return true
}

func (c *MPD) PlaylistID() string      { return c.Cfg.PlaylistID }
func (c *MPD) SetPlaylistID(id string) { c.Cfg.PlaylistID = id }

func (c *MPD) CreatePlaylist(tracks []*models.Track) error {
	finalPath := c.Cfg.PlaylistDir + c.Cfg.PlaylistName + ".m3u"
	dir := filepath.Dir(finalPath)

	// Write to a temp file in the same directory and rename into place so an
	// existing playlist is never truncated or lost on write failure.
	// New playlists use the process umask. Keep replacements private until
	// the complete file is ready to take the original permissions.
	mode := os.FileMode(0o666)
	existing, err := os.Stat(finalPath)
	if err == nil {
		mode = 0o600
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to inspect playlist: %w", err)
	}
	tmpPath := filepath.Join(dir, ".explo-"+rand.Text()+".m3u.tmp")
	tmp, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = os.Remove(tmpPath)
	}

	var wrote int
	for _, track := range tracks {
		if track.Present {
			if _, err := tmp.Write([]byte(track.File + "\n")); err != nil {
				_ = tmp.Close()
				cleanup()
				return fmt.Errorf("failed to write song to playlist: %w", err)
			}
			wrote++
		}
	}
	if wrote == 0 {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("no present tracks to write to playlist %q", c.Cfg.PlaylistName)
	}
	if existing != nil {
		if err := tmp.Chmod(existing.Mode().Perm()); err != nil {
			_ = tmp.Close()
			cleanup()
			return fmt.Errorf("failed to preserve playlist permissions: %w", err)
		}
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("failed to close playlist file: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		cleanup()
		return fmt.Errorf("failed to publish playlist file: %w", err)
	}
	c.Cfg.PlaylistID = finalPath
	return nil
}

func (c *MPD) SearchPlaylist() error {
	if _, err := os.Stat(c.Cfg.PlaylistDir+c.Cfg.PlaylistName+".m3u"); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("did not find playlist: %s", c.Cfg.PlaylistName)
	} else {
		c.Cfg.PlaylistID = c.Cfg.PlaylistDir+c.Cfg.PlaylistName+".m3u"
		return nil
	}
}

func (c *MPD) UpdatePlaylist() error {
	return nil
}

func (c *MPD) DeletePlaylist() error {
	if c.Cfg.PlaylistID != "" {
		if err := os.Remove(c.Cfg.PlaylistID); err != nil {
			return fmt.Errorf("failed to delete playlist: %s", err.Error())
		}
		return nil
	}
	// Nothing to delete is not a failure; the caller would only log a warning
	// about a playlist that was never there.
	slog.Debug("no mpd playlist to delete", "playlist", c.Cfg.PlaylistName)
	return nil
}

func (c MPD) findTrack(name, path string) (string, error) {
	var foundPath string
    errorFound := errors.New("file found")
    err := filepath.WalkDir(path, func(currentPath string, d os.DirEntry, err error) error {
    if err != nil {
        return err
    }
    if d.Name() == name {
		foundPath = currentPath
        return errorFound
    }
    return nil
   })
   if errors.Is(err, errorFound) {
		return foundPath, nil
   }

   return "", fmt.Errorf("no file found named %s in %s: %s", name, path, err)
}