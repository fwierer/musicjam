package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/FullStackKlerant/musicjam/backend/membership/client"
	"github.com/FullStackKlerant/musicjam/backend/membership/events"
)

func TestOutboxSurvivesPublishFailureAndRestart(t *testing.T) {
	dir := t.TempDir()
	api, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(api.Handler())
	defer httpServer.Close()
	remote := client.New(httpServer.URL)
	if _, err := remote.Bootstrap("room-1", seed()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Add("room-1", "new-user", "Alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Add("room-1", "new-user", "Alice renamed"); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Remove("room-1", "host-secret", "guest-public"); err != nil {
		t.Fatal(err)
	}
	err = api.Drain(context.Background(), func(context.Context, events.Change) error { return errors.New("broker unavailable") })
	if err == nil {
		t.Fatal("publish failure was ignored")
	}
	restarted, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	var changes []events.Change
	err = restarted.Drain(context.Background(), func(_ context.Context, change events.Change) error {
		changes = append(changes, change)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"member.added", "member.added", "member.updated", "member.removed"}
	if len(changes) != len(want) {
		t.Fatalf("got %d pending changes", len(changes))
	}
	for i, change := range changes {
		if !change.Valid() || change.Type != want[i] || change.State.Revision != uint64(i+1) {
			t.Fatalf("invalid event at %d", i)
		}
	}
	if _, exists := changes[3].State.Members["guest-secret"]; exists {
		t.Fatal("removal event contains removed member")
	}
	restarted, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.Drain(context.Background(), func(context.Context, events.Change) error {
		t.Fatal("confirmed event was not removed from disk")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
