package membership

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func sequentialIDs() func() string {
	next := 0
	return func() string { next++; return fmt.Sprintf("public-%d", next) }
}

func TestRegistryLifecycle(t *testing.T) {
	registry := New("host-secret", "Host", sequentialIDs())
	host, ok := registry.Member("host-secret")
	if !ok || !host.IsHost || registry.HostID() != "host-secret" || !registry.IsHost("host-secret") {
		t.Fatal("host not registered")
	}
	bob := registry.Add("bob-secret", "Bob")
	alice := registry.Add("alice-secret", "Alice")
	renamed := registry.Add("bob-secret", "Aaron")
	if bob.ID == alice.ID || renamed.ID != bob.ID || renamed.Name != "Aaron" || renamed.IsHost {
		t.Fatalf("join or rename changed identity: %+v", renamed)
	}
	members := registry.List()
	if len(members) != 3 || members[0].ID != host.ID || members[1].ID != bob.ID || members[2].ID != alice.ID {
		t.Fatalf("wrong ordering: %+v", members)
	}
	if _, err := registry.Remove(host.ID); !errors.Is(err, ErrRemoveHost) {
		t.Fatalf("host removal: %v", err)
	}
	if _, err := registry.Remove("bob-secret"); !errors.Is(err, ErrMemberNotFound) {
		t.Fatalf("private ID used for removal: %v", err)
	}
	removed, err := registry.Remove(bob.ID)
	if err != nil || removed.UserID != "bob-secret" {
		t.Fatalf("wrong removed member: %+v (%v)", removed, err)
	}
	if _, ok := registry.Member("bob-secret"); ok {
		t.Fatal("removed member still present")
	}
	if _, err := registry.Remove(bob.ID); !errors.Is(err, ErrMemberNotFound) {
		t.Fatalf("second removal: %v", err)
	}
}

func TestRestorePreservesIdentityAndDoesNotExposeSessions(t *testing.T) {
	snapshot := map[string]Member{
		"host-secret":  {ID: "existing-host", UserID: "wrong-user", Name: "Host", IsHost: false},
		"guest-secret": {ID: "existing-guest", UserID: "wrong-user", Name: "Guest", IsHost: true},
	}
	registry := Restore("host-secret", snapshot, sequentialIDs())
	host, _ := registry.Member("host-secret")
	guest, _ := registry.Member("guest-secret")
	if host.ID != "existing-host" || host.UserID != "host-secret" || !host.IsHost || guest.IsHost || guest.UserID != "guest-secret" {
		t.Fatalf("wrong restored identities: %+v, %+v", host, guest)
	}
	if _, err := registry.Remove(host.ID); !errors.Is(err, ErrRemoveHost) {
		t.Fatal("restored host can be removed")
	}
	if _, exists := registry.Member("wrong-user"); exists {
		t.Fatal("serialized private ID was trusted")
	}
	if renamed := registry.Add("guest-secret", "Renamed"); renamed.ID != guest.ID {
		t.Fatal("restored guest got a new public ID")
	}
	delete(snapshot, "host-secret")
	copy := registry.Members()
	delete(copy, "host-secret")
	copy["guest-secret"] = Member{Name: "Overwritten"}
	listed := registry.List()
	listed[0].Name = "Changed outside registry"
	if actual, exists := registry.Member("host-secret"); !exists || actual.Name != "Host" {
		t.Fatal("snapshot mutation changed registry")
	}
	if actual, _ := registry.Member("guest-secret"); actual.Name != "Renamed" {
		t.Fatal("snapshot shares member storage")
	}
	publicJSON, err := json.Marshal(registry.List())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"host-secret", "guest-secret", "wrong-user", "UserID"} {
		if strings.Contains(string(publicJSON), secret) {
			t.Fatalf("public response leaks session data: %s", publicJSON)
		}
	}
}

func TestCleanName(t *testing.T) {
	if _, err := CleanName(" \t\n"); !errors.Is(err, ErrNameRequired) {
		t.Fatalf("blank name: %v", err)
	}
	if _, err := CleanName(strings.Repeat("a", MaxNameLength+1)); !errors.Is(err, ErrNameTooLong) {
		t.Fatalf("long name: %v", err)
	}
	if name, err := CleanName("  Alex  "); err != nil || name != "Alex" {
		t.Fatalf("name not trimmed: %q, %v", name, err)
	}
	if _, err := CleanName(strings.Repeat("\u00e4", MaxNameLength)); err != nil {
		t.Fatalf("name length counted bytes: %v", err)
	}
}

func TestRegistryConcurrentAccess(t *testing.T) {
	registry := New("host-secret", "Host", sequentialIDs())
	var workers sync.WaitGroup
	for index := range 40 {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			userID := fmt.Sprintf("guest-%d", index)
			member := registry.Add(userID, userID)
			registry.List()
			registry.Members()
			if _, ok := registry.Member(userID); !ok {
				t.Error("member disappeared")
			}
			if _, err := registry.Remove(member.ID); err != nil {
				t.Error(err)
			}
		}(index)
	}
	workers.Wait()
	if members := registry.List(); len(members) != 1 || !members[0].IsHost {
		t.Fatalf("wrong final membership: %+v", members)
	}
}
