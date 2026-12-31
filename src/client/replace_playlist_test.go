package client

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"explo/src/config"
	"explo/src/models"
	"explo/src/util"
)

type replaceStubAPI struct {
	playlistID string
	oldID      string
	newID      string

	refreshErr error
	searchErr  error
	createErr  error
	updateErr  error
	deleteErr  error

	calls      []string
	deletedIDs []string
}

func (s *replaceStubAPI) GetLibrary() error { return nil }
func (s *replaceStubAPI) GetAuth() error    { return nil }
func (s *replaceStubAPI) AddHeader() error  { return nil }
func (s *replaceStubAPI) AddLibrary() error { return nil }

func (s *replaceStubAPI) RefreshLibrary() error {
	s.calls = append(s.calls, "refresh")
	return s.refreshErr
}

func (s *replaceStubAPI) CheckRefreshState() bool { return true }

func (s *replaceStubAPI) SearchSongs([]*models.Track) error {
	s.calls = append(s.calls, "searchSongs")
	return nil
}

func (s *replaceStubAPI) SearchPlaylist() error {
	s.calls = append(s.calls, "searchPlaylist")
	if s.searchErr != nil {
		return s.searchErr
	}
	s.playlistID = s.oldID
	return nil
}

func (s *replaceStubAPI) CreatePlaylist([]*models.Track) error {
	s.calls = append(s.calls, "create")
	if s.createErr != nil {
		return s.createErr
	}
	s.playlistID = s.newID
	return nil
}

func (s *replaceStubAPI) UpdatePlaylist() error {
	s.calls = append(s.calls, "update")
	return s.updateErr
}

func (s *replaceStubAPI) DeletePlaylist() error {
	s.calls = append(s.calls, "delete")
	s.deletedIDs = append(s.deletedIDs, s.playlistID)
	return s.deleteErr
}

func (s *replaceStubAPI) PlaylistID() string      { return s.playlistID }
func (s *replaceStubAPI) SetPlaylistID(id string) { s.playlistID = id }

func newStubClient(api *replaceStubAPI) *Client {
	return &Client{
		System: "plex",
		Cfg:    &config.ClientConfig{PlaylistName: "Weekly Exploration"},
		API:    api,
	}
}

func TestClientReplacePlaylist_KeepsOldOnRefreshFailure(t *testing.T) {
	api := &replaceStubAPI{oldID: "old-1", newID: "new-2", refreshErr: fmt.Errorf("plex 500")}
	c := newStubClient(api)

	if err := c.ReplacePlaylist([]*models.Track{{ID: "1", Present: true}}); err == nil {
		t.Fatal("ReplacePlaylist() = nil, want error on refresh failure")
	}
	if len(api.deletedIDs) != 0 {
		t.Errorf("deleted %v, want existing playlist preserved when refresh fails", api.deletedIDs)
	}
}

func TestClientReplacePlaylist_KeepsOldOnCreateFailure(t *testing.T) {
	api := &replaceStubAPI{oldID: "old-1", newID: "new-2", createErr: fmt.Errorf("create failed")}
	c := newStubClient(api)

	if err := c.ReplacePlaylist([]*models.Track{{ID: "1", Present: true}}); err == nil {
		t.Fatal("ReplacePlaylist() = nil, want error on create failure")
	}
	if len(api.deletedIDs) != 0 {
		t.Errorf("deleted %v, want existing playlist preserved when create fails", api.deletedIDs)
	}
}

func TestClientReplacePlaylist_KeepsOldOnUpdateFailure(t *testing.T) {
	api := &replaceStubAPI{oldID: "old-1", newID: "new-2", updateErr: fmt.Errorf("update failed")}
	c := newStubClient(api)

	if err := c.ReplacePlaylist([]*models.Track{{ID: "1", Present: true}}); err == nil {
		t.Fatal("ReplacePlaylist() = nil, want error on update failure")
	}
	if !reflect.DeepEqual(api.deletedIDs, []string{"new-2"}) {
		t.Errorf("deleted %v, want only the failed replacement", api.deletedIDs)
	}
	if api.PlaylistID() != api.oldID {
		t.Errorf("active playlist = %q, want %q", api.PlaylistID(), api.oldID)
	}
}

func TestClientReplacePlaylist_UpdateFailureKeepsSameID(t *testing.T) {
	api := &replaceStubAPI{oldID: "same", newID: "same", updateErr: fmt.Errorf("update failed")}
	if err := newStubClient(api).ReplacePlaylist([]*models.Track{{ID: "1", Present: true}}); err == nil {
		t.Fatal("expected update failure")
	}
	if len(api.deletedIDs) != 0 {
		t.Errorf("deleted in-place playlist %v", api.deletedIDs)
	}
}

func TestClientReplacePlaylist_DeletesOldOnlyAfterCreateAndUpdate(t *testing.T) {
	api := &replaceStubAPI{oldID: "old-1", newID: "new-2"}
	c := newStubClient(api)

	if err := c.ReplacePlaylist([]*models.Track{{ID: "1", Present: true}}); err != nil {
		t.Fatalf("ReplacePlaylist() = %v, want nil", err)
	}

	wantCalls := []string{"refresh", "searchSongs", "searchPlaylist", "create", "update", "delete"}
	if !reflect.DeepEqual(api.calls, wantCalls) {
		t.Errorf("call order = %v, want %v", api.calls, wantCalls)
	}
	if !reflect.DeepEqual(api.deletedIDs, []string{"old-1"}) {
		t.Errorf("deletedIDs = %v, want [old-1]", api.deletedIDs)
	}
	if got := api.PlaylistID(); got != "new-2" {
		t.Errorf("active PlaylistID = %q, want new-2 for subsequent artwork upload", got)
	}
}

func TestClientReplacePlaylist_SkipsDeleteWhenIDUnchanged(t *testing.T) {
	// MPD renames over the same path, so oldID == newID; ReplacePlaylist must
	// not delete the newly written file.
	api := &replaceStubAPI{oldID: "/playlists/weekly.m3u", newID: "/playlists/weekly.m3u"}
	c := newStubClient(api)

	if err := c.ReplacePlaylist([]*models.Track{{File: "a.flac", Present: true}}); err != nil {
		t.Fatalf("ReplacePlaylist() = %v, want nil", err)
	}
	if len(api.deletedIDs) != 0 {
		t.Errorf("deleted %v, want no delete when oldID == newID", api.deletedIDs)
	}
}

func TestPlexCreatePlaylist_NoTracksAddedCleansUpEmptyPlaylist(t *testing.T) {
	var deleted bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/playlists":
			_, _ = w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"empty-99"}]}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/playlists/empty-99":
			deleted = true
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)

	plex := NewPlex(testConfig(server.URL, ""), util.NewHttp(util.HttpClientConfig{Timeout: 5}))
	// Tracks with no Plex ID cannot be added.
	err := plex.CreatePlaylist([]*models.Track{{Title: "Unmatched"}})
	if err == nil {
		t.Fatal("CreatePlaylist() = nil, want error when no tracks were added")
	}
	if !deleted {
		t.Error("empty newly created playlist was not cleaned up")
	}
	if plex.PlaylistID() != "" {
		t.Errorf("PlaylistID = %q, want empty after cleanup", plex.PlaylistID())
	}
}

func TestClientReplacePlaylist_RollbackFailureRestoresOldID(t *testing.T) {
	api := &replaceStubAPI{oldID: "old", newID: "new", updateErr: errors.New("update failed"), deleteErr: errors.New("delete failed")}
	err := newStubClient(api).ReplacePlaylist([]*models.Track{{ID: "1", Present: true}})
	if !errors.Is(err, api.updateErr) || !errors.Is(err, api.deleteErr) {
		t.Errorf("want both update and rollback errors, got %v", err)
	}
	if api.PlaylistID() != api.oldID || !reflect.DeepEqual(api.deletedIDs, []string{"new"}) {
		t.Errorf("active ID = %q, attempted deletes = %v", api.PlaylistID(), api.deletedIDs)
	}
}

func TestClientReplacePlaylist_NoRollbackWhenOldIDUnknown(t *testing.T) {
	api := &replaceStubAPI{searchErr: errors.New("lookup failed"), newID: "possibly-existing", updateErr: errors.New("update failed")}
	if err := newStubClient(api).ReplacePlaylist([]*models.Track{{ID: "1", Present: true}}); err == nil {
		t.Fatal("expected update failure")
	}
	if len(api.deletedIDs) != 0 {
		t.Errorf("deleted unverified playlist %v", api.deletedIDs)
	}
}
