package main

import (
	"fmt"
	"testing"

	"explo/src/client"
	"explo/src/config"
	"explo/src/models"
)

type failingPlaylistAPI struct {
	createErr error
}

func (f *failingPlaylistAPI) GetLibrary() error                 { return nil }
func (f *failingPlaylistAPI) GetAuth() error                    { return nil }
func (f *failingPlaylistAPI) AddHeader() error                  { return nil }
func (f *failingPlaylistAPI) AddLibrary() error                 { return nil }
func (f *failingPlaylistAPI) RefreshLibrary() error             { return nil }
func (f *failingPlaylistAPI) CheckRefreshState() bool           { return true }
func (f *failingPlaylistAPI) SearchSongs([]*models.Track) error { return nil }
func (f *failingPlaylistAPI) SearchPlaylist() error             { return nil }
func (f *failingPlaylistAPI) CreatePlaylist([]*models.Track) error {
	return f.createErr
}
func (f *failingPlaylistAPI) UpdatePlaylist() error { return nil }
func (f *failingPlaylistAPI) DeletePlaylist() error { return nil }

func TestPublishPlaylist_ReturnsErrorOnFailure(t *testing.T) {
	cfg := &config.Config{
		System:          "plex",
		ReplacePlaylist: true,
		ClientCfg:       config.ClientConfig{PlaylistName: "Weekly Exploration"},
	}
	c := &client.Client{
		System: "plex",
		Cfg:    &cfg.ClientCfg,
		API:    &failingPlaylistAPI{createErr: fmt.Errorf("plex rejected playlist")},
	}

	if err := publishPlaylist(cfg, c, []*models.Track{{Title: "Song"}}); err == nil {
		t.Fatal("publishPlaylist() = nil, want error when playlist creation fails")
	}
}

func TestPublishPlaylist_ReturnsNilOnSuccess(t *testing.T) {
	cfg := &config.Config{
		System:    "plex",
		ClientCfg: config.ClientConfig{PlaylistName: "Weekly Exploration"},
	}
	c := &client.Client{
		System: "plex",
		Cfg:    &cfg.ClientCfg,
		API:    &failingPlaylistAPI{},
	}

	if err := publishPlaylist(cfg, c, []*models.Track{{Title: "Song"}}); err != nil {
		t.Fatalf("publishPlaylist() = %v, want nil", err)
	}
}
