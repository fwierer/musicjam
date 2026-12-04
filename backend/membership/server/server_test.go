package server

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/FullStackKlerant/musicjam/backend/membership"
	"github.com/FullStackKlerant/musicjam/backend/membership/client"
)

func seed() membership.Snapshot {
	return membership.Snapshot{HostID: "host-secret", Members: map[string]membership.Member{
		"host-secret":  {ID: "host-public", Name: "Host", IsHost: true},
		"guest-secret": {ID: "guest-public", Name: "Guest"},
	}}
}

func requireStatus(t *testing.T, err error, status int) {
	t.Helper()
	var apiError *client.APIError
	if !errors.As(err, &apiError) || apiError.Status != status {
		t.Fatalf("got %v, want status %d", err, status)
	}
}

func TestHTTPMembershipLifecycleAndRestart(t *testing.T) {
	dir := t.TempDir()
	api, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	remote := client.New(server.URL)
	state, err := remote.Bootstrap("room-1", seed())
	if err != nil || state.Members["guest-secret"].ID != "guest-public" {
		t.Fatal("legacy migration changed IDs", err)
	}
	state, err = remote.Add("room-1", "third-secret", "  Alice  ")
	if err != nil || state.Members["third-secret"].Name != "Alice" {
		t.Fatal(state, err)
	}
	id := state.Members["third-secret"].ID
	state, err = remote.Add("room-1", "third-secret", "Alice renamed")
	if err != nil || state.Members["third-secret"].ID != id {
		t.Fatal("rename changed public ID", err)
	}
	members, err := remote.List("room-1")
	if err != nil || len(members) != 3 || !members[0].IsHost {
		t.Fatal(members, err)
	}
	for _, member := range members {
		if member.UserID != "" {
			t.Fatal("public list exposed session ID")
		}
	}
	_, err = remote.Remove("room-1", "guest-secret", "host-public")
	requireStatus(t, err, 403)
	_, err = remote.Remove("room-1", "host-secret", "host-public")
	requireStatus(t, err, 400)
	removed, err := remote.Remove("room-1", "host-secret", "guest-public")
	if err != nil || removed.UserID != "guest-secret" {
		t.Fatal(removed, err)
	}
	_, err = remote.Authorize("room-1", "guest-secret")
	requireStatus(t, err, 404)
	state, err = remote.Bootstrap("room-1", seed())
	if err != nil || len(state.Members) != 2 || state.Members["guest-secret"].ID != "" {
		t.Fatal("stale Core data resurrected removed member", err)
	}
	conflict := seed()
	conflict.HostID = "different-host"
	_, err = remote.Bootstrap("room-1", conflict)
	requireStatus(t, err, 409)
	server.Close()
	restarted, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	server2 := httptest.NewServer(restarted.Handler())
	defer server2.Close()
	reloaded, err := client.New(server2.URL).Authorize("room-1", "third-secret")
	if err != nil || reloaded.ID != id || reloaded.Name != "Alice renamed" || reloaded.IsHost {
		t.Fatal("restart lost member", reloaded, err)
	}
	_, err = client.New(server2.URL).Authorize("room-1", "guest-secret")
	requireStatus(t, err, 404)
}

func TestPersistFailureDoesNotCommitMember(t *testing.T) {
	api, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	remote := client.New(server.URL)
	if _, err = remote.Bootstrap("room-1", seed()); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err = os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	api.dataDir = blocker
	_, err = remote.Add("room-1", "new-secret", "New")
	requireStatus(t, err, 500)
	_, err = remote.Authorize("room-1", "new-secret")
	requireStatus(t, err, 404)
	_, err = remote.Remove("room-1", "host-secret", "guest-public")
	requireStatus(t, err, 500)
	if _, err = remote.Authorize("room-1", "guest-secret"); err != nil {
		t.Fatal("failed delete changed membership", err)
	}
}

func TestLegacyMissingNameAndIdentityMigration(t *testing.T) {
	api, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	legacy := seed()
	legacy.Members["guest-secret"] = membership.Member{}
	state, err := client.New(server.URL).Bootstrap("legacy", legacy)
	if err != nil || state.Members["guest-secret"].ID == "" || state.Members["guest-secret"].Name != "(no name)" {
		t.Fatal("legacy member not migrated", state, err)
	}
	_, err = client.New(server.URL).Add("legacy", "new-secret", "")
	requireStatus(t, err, 400)
}
