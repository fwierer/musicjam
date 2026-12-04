package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FullStackKlerant/musicjam/backend/membership"
	"github.com/FullStackKlerant/musicjam/backend/membership/client"
	"github.com/FullStackKlerant/musicjam/backend/membership/server"
	"github.com/FullStackKlerant/musicjam/backend/room"
)

func setupMembershipService(t *testing.T) (*http.ServeMux, *httptest.Server) {
	t.Helper()
	oldRooms, oldSessions, oldDir, oldDB := rooms, sessions, room.DataDir, room.DBURL
	t.Cleanup(func() { rooms, sessions = oldRooms, oldSessions; room.ConfigureStore(oldDB, oldDir) })
	rooms = map[string]*room.Room{}
	sessions = map[string]*Session{}
	room.ConfigureStore("", t.TempDir())
	service, err := server.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(service.Handler())
	t.Cleanup(api.Close)
	t.Setenv("MEMBERSHIP_URL", api.URL)
	mux := http.NewServeMux()
	registerHandlers(mux)
	return mux, api
}

func TestCoreUsesMembershipService(t *testing.T) {
	mux, api := setupMembershipService(t)
	moderationRequest(t, mux, http.MethodPost, "/api/room/create?name=Host", "host", "", 200)
	code := sessions["host"].RoomCode
	moderationRequest(t, mux, http.MethodPost, "/api/room/join?code="+code+"&name=Guest", "guest", "", 200)
	w := moderationRequest(t, mux, http.MethodGet, "/api/room/getRoomMembers?code="+code, "", "", 200)
	var members []membership.Member
	if err := json.Unmarshal(w.Body.Bytes(), &members); err != nil || len(members) != 2 {
		t.Fatal(members, err)
	}
	for _, secret := range []string{`"host"`, `"guest"`, "host_id", "removed_user_id"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("Core exposed private transport data")
		}
	}
	sessions["guest"].IsHost = true // Stale/spoofed local role must not authorize a host action.
	body := `{"memberId":"` + members[0].ID + `"}`
	moderationRequest(t, mux, http.MethodDelete, "/api/room/removeRoomMember", "guest", body, 403)
	body = `{"memberId":"` + members[1].ID + `"}`
	moderationRequest(t, mux, http.MethodDelete, "/api/room/removeRoomMember", "host", body, 200)
	if _, err := client.New(api.URL).Authorize(code, "guest"); err == nil {
		t.Fatal("Core removed only its local cache")
	}
	moderationRequest(t, mux, http.MethodGet, "/api/session", "guest", "", 401)
	// Restore a Core snapshot while the separate service retains its own state.
	rooms = room.LoadExistingRoomsFromDatabase(room.DataDir)
	if err := syncMembershipRooms(rooms); err != nil {
		t.Fatal(err)
	}
	sessions = loadSessionsFromRooms(rooms)
	moderationRequest(t, mux, http.MethodGet, "/api/session", "host", "", 200)
	if sessions["guest"] != nil {
		t.Fatal("removed session came back after restart")
	}
}

func TestMembershipOutageFailsClosed(t *testing.T) {
	mux, api := setupMembershipService(t)
	moderationRequest(t, mux, http.MethodPost, "/api/room/create?name=Host", "host", "", 200)
	code := sessions["host"].RoomCode
	api.Close()
	moderationRequest(t, mux, http.MethodGet, "/api/session", "host", "", 503)
	moderationRequest(t, mux, http.MethodGet, "/api/room/queue", "host", "", 503)
	moderationRequest(t, mux, http.MethodPost, "/api/room/skip", "host", "", 503)
	moderationRequest(t, mux, http.MethodPost, "/api/room/join?code="+code+"&name=Guest", "guest", "", 503)
	moderationRequest(t, mux, http.MethodGet, "/api/room/getRoomMembers?code="+code, "", "", 503)
	moderationRequest(t, mux, http.MethodPost, "/api/room/create?name=Another", "another", "", 503)
	if len(rooms) != 1 {
		t.Fatal("failed service call created a local room")
	}
}

func TestServiceStateWinsOverStaleCoreSnapshot(t *testing.T) {
	_, api := setupMembershipService(t)
	rm := room.NewRoom("host", "Host", func(string) bool { return false })
	guest := rm.AddMember("guest", "Guest")
	rooms = map[string]*room.Room{rm.Code(): rm}
	if err := syncMembershipRooms(rooms); err != nil {
		t.Fatal(err)
	}
	if _, err := client.New(api.URL).Remove(rm.Code(), "host", guest.ID); err != nil {
		t.Fatal(err)
	}
	// The room JSON still contains the guest, but must not overwrite remote state.
	loaded := room.LoadExistingRoomsFromDatabase(room.DataDir)
	if err := syncMembershipRooms(loaded); err != nil {
		t.Fatal(err)
	}
	if len(loaded[rm.Code()].Members()) != 1 {
		t.Fatal("legacy snapshot overrode the membership service")
	}
	if session := loadSessionsFromRooms(loaded)["guest"]; session != nil {
		t.Fatal("stale guest was authorized")
	}
}
