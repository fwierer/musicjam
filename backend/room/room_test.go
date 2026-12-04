package room

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/FullStackKlerant/musicjam/backend/membership"
)

func TestGenreAndRequestOrder(t *testing.T) {
	oldDir := DataDir
	t.Cleanup(func() { DataDir = oldDir })
	DataDir = t.TempDir()

	if genre, err := CleanGenre(" classical "); err != nil || genre != "Classical" {
		t.Fatal(genre, err)
	}
	if _, err := CleanGenre("invented"); err == nil {
		t.Fatal("unknown genre accepted")
	}
	rm := NewRoom("host", "Host", func(string) bool { return false })
	first := &SongRequest{ID: "1", Song: Song{ID: "1", VideoID: "same"}, Status: Review}
	second := &SongRequest{ID: "2", Song: Song{ID: "2", VideoID: "same"}, Status: Allow}
	third := &SongRequest{ID: "3", Song: Song{ID: "3"}, Status: Block}
	rm.Requests = []*SongRequest{first, second, third}
	rm.ReleaseApproved()
	if len(rm.Queue) != 0 {
		t.Fatal("later approval passed an unresolved review")
	}
	if err := rm.DecideRequest("1", Allow); err != nil {
		t.Fatal(err)
	}
	if len(rm.Queue) != 2 || rm.Queue[0].ID != "1" || rm.Queue[1].ID != "2" {
		t.Fatalf("wrong order: %+v", rm.Queue)
	}
	rm.ReleaseApproved()
	if len(rm.Queue) != 2 {
		t.Fatal("duplicated admission")
	}
	if err := rm.DecideRequest("2", Block); err == nil {
		t.Fatal("already queued request changed")
	}
	if err := rm.DecideRequest("3", Allow); err != nil {
		t.Fatal(err)
	}
	if len(rm.Queue) != 3 || rm.Queue[2].ID != "3" {
		t.Fatal("override must go to the end")
	}
	if err := rm.DecideRequest("missing", Allow); err == nil {
		t.Fatal("unknown request accepted")
	}
	if err := rm.DecideRequest("1", "invalid"); err == nil {
		t.Fatal("invalid decision accepted")
	}
}

func TestRoomPersistenceAndMembersUnit(t *testing.T) {
	oldDir := DataDir
	t.Cleanup(func() { DataDir = oldDir })
	DataDir = t.TempDir()

	if name, err := CleanRoomName("", "Alex"); err != nil || name != "Alex's Jam" {
		t.Fatalf("expected default room name, got %q (%v)", name, err)
	}
	if _, err := CleanRoomName(strings.Repeat("x", MaxRoomNameLength+1), "Alex"); !errors.Is(err, ErrRoomNameTooLong) {
		t.Fatalf("expected ErrRoomNameTooLong, got %v", err)
	}

	rm := NewRoom("host-uid", "Host", func(string) bool { return false })
	guest := rm.AddMember("guest-uid", "Guest")
	rm.Queue = append(rm.Queue, Song{ID: "s1", VideoID: "v1", Title: "Song 1", Channel: "Chan"})
	rm.Save()

	if !strings.Contains(rm.String(), "Song 1 - Chan") {
		t.Fatalf("unexpected String() output: %s", rm.String())
	}

	loaded := LoadExistingRoomsFromDatabase(DataDir)
	restored := loaded[rm.Code()]
	if restored == nil {
		t.Fatal("room was not loaded from disk")
	}
	if m, ok := restored.Member("guest-uid"); !ok || m.UserID != "guest-uid" || m.ID != guest.ID {
		t.Fatalf("guest member not properly restored: %+v", m)
	}
	if !restored.IsHost("host-uid") || restored.IsHost("guest-uid") {
		t.Fatal("host rights changed after loading persisted membership")
	}
	if len(restored.Members()) != 2 {
		t.Fatalf("expected 2 members, got %d", len(restored.Members()))
	}
	if _, err := restored.RemoveMember(restored.MemberList()[0].ID); !errors.Is(err, membership.ErrRemoveHost) {
		t.Fatalf("expected ErrRemoveHost, got %v", err)
	}
	if _, err := restored.RemoveMember(guest.ID); err != nil {
		t.Fatalf("unexpected error removing guest: %v", err)
	}
	loadedAgain := LoadExistingRoomsFromDatabase(DataDir)[rm.Code()]
	if loadedAgain == nil || len(loadedAgain.Members()) != 1 {
		t.Fatal("member removal was not persisted")
	}
}

func TestRemoteDatabaseStoreRoundTrip(t *testing.T) {
	oldDBURL, oldDir := DBURL, DataDir
	t.Cleanup(func() { ConfigureStore(oldDBURL, oldDir) })

	var mu sync.Mutex
	stored := map[string][]byte{}
	dbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/rooms":
			mu.Lock()
			items := make([]json.RawMessage, 0, len(stored))
			for _, raw := range stored {
				items = append(items, json.RawMessage(raw))
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(items)
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/rooms/"):
			code := strings.TrimPrefix(r.URL.Path, "/rooms/")
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			mu.Lock()
			stored[code] = body
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":"saved"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer dbSrv.Close()

	ConfigureStore(dbSrv.URL, "")
	rm := NewRoom("host-uid", "Host", func(string) bool { return false })
	rm.Name = "Remote Jam"
	guest := rm.AddMember("guest-uid", "Guest")
	rm.Queue = append(rm.Queue, Song{ID: "s1", VideoID: "abcdefghijk", Title: "Remote Song", Channel: "Chan"})
	rm.Save()

	loaded := LoadRooms()
	restored := loaded[rm.Code()]
	if restored == nil {
		t.Fatal("expected room to be restored from remote DB")
	}
	if restored.Name != "Remote Jam" || len(restored.Queue) != 1 || restored.Queue[0].Title != "Remote Song" {
		t.Fatalf("unexpected restored room: %+v", restored)
	}
	if m, ok := restored.Member("guest-uid"); !ok || m.UserID != "guest-uid" || m.ID != guest.ID {
		t.Fatalf("expected guest UserID restored, got %+v", m)
	}
}

func TestLegacyRoomMembershipJSON(t *testing.T) {
	oldDir, oldURL := DataDir, DBURL
	t.Cleanup(func() { ConfigureStore(oldURL, oldDir) })
	ConfigureStore("", t.TempDir())
	// This is the on-disk contract used before the membership package existed.
	data := []byte(`{
		"room_code":"existing-room", "name":"Existing Jam", "host_id":"host-secret",
		"members":{
			"host-secret":{"id":"public-host","name":"Host","isHost":true},
			"guest-secret":{"id":"public-guest","name":"Guest","isHost":false}
		},
		"queue":[], "genre":"Rock", "requests":[], "next_request":0, "updated_at":123
	}`)
	rm, ok := decodeRoomJSON(data, 0)
	if !ok || !rm.IsHost("host-secret") || rm.IsHost("guest-secret") {
		t.Fatal("existing room host rights were not restored")
	}
	guest, exists := rm.Member("guest-secret")
	if !exists || guest.ID != "public-guest" || guest.UserID != "guest-secret" {
		t.Fatalf("existing member identity changed: %+v", guest)
	}
	rm.Save()
	saved, err := os.ReadFile(filepath.Join(DataDir, "room_existing-room.json"))
	if err != nil {
		t.Fatal(err)
	}
	var persisted struct {
		HostID  string `json:"host_id"`
		Members map[string]struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			IsHost bool   `json:"isHost"`
		} `json:"members"`
	}
	if err := json.Unmarshal(saved, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.HostID != "host-secret" || len(persisted.Members) != 2 || persisted.Members["guest-secret"].ID != "public-guest" || !persisted.Members["host-secret"].IsHost {
		t.Fatal("saved room no longer matches the existing JSON contract")
	}
}
