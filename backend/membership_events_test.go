package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/FullStackKlerant/musicjam/backend/membership"
	"github.com/FullStackKlerant/musicjam/backend/membership/client"
	"github.com/FullStackKlerant/musicjam/backend/membership/events"
	"github.com/FullStackKlerant/musicjam/backend/membership/server"
)

func TestMembershipEventsIgnoreDuplicateAndOlderState(t *testing.T) {
	mux, _ := setupMembershipService(t)
	moderationRequest(t, mux, http.MethodPost, "/api/room/create?name=Host", "host", "", 200)
	code := sessions["host"].RoomCode
	state := rooms[code].MembershipSnapshot()
	state.Revision = 3
	state.Members["guest"] = membership.Member{ID: "guest-public", Name: "Guest"}
	added := events.Change{ID: "add", Type: "member.added", RoomCode: code, State: state}
	if err := applyMembershipChange(added); err != nil {
		t.Fatal(err)
	}
	if sessions["guest"] == nil {
		t.Fatal("event did not create local session")
	}
	removedState := membership.Snapshot{Revision: 4, HostID: "host", Members: map[string]membership.Member{"host": state.Members["host"]}}
	removed := events.Change{ID: "remove", Type: "member.removed", RoomCode: code, State: removedState}
	if err := applyMembershipChange(removed); err != nil {
		t.Fatal(err)
	}
	applyMembershipChange(added)
	applyMembershipChange(removed)
	if sessions["guest"] != nil || len(rooms[code].Members()) != 1 {
		t.Fatal("old or duplicated events restored removed guest")
	}
	state.Revision = 2
	if rooms[code].RestoreMembership(state) {
		t.Fatal("stale HTTP reply overwrote newer event")
	}
}

// Run only against an isolated RabbitMQ instance; this uses the real production
// exchange/queue names and must not consume messages from an active MusicJam.
func TestRabbitMQMembershipDelivery(t *testing.T) {
	endpoint := os.Getenv("RABBITMQ_TEST_URL")
	if endpoint == "" {
		t.Skip("set RABBITMQ_TEST_URL to an isolated test broker")
	}
	mux, _ := setupMembershipService(t)
	service, err := server.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(service.Handler())
	t.Cleanup(api.Close)
	t.Setenv("MEMBERSHIP_URL", api.URL)
	moderationRequest(t, mux, http.MethodPost, "/api/room/create?name=Host", "host", "", 200)
	code := sessions["host"].RoomCode
	remote := client.New(api.URL)
	publisher := events.NewPublisher(endpoint)
	defer publisher.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	published := make(chan struct{})
	go func() { defer close(published); service.RunPublisher(ctx, publisher) }()
	go func() { defer close(done); events.Subscribe(ctx, endpoint, applyMembershipChange) }()
	t.Cleanup(func() { cancel(); <-done; <-published })
	state, err := remote.Add(code, "event-guest", "Original")
	if err != nil {
		t.Fatal(err)
	}
	publish := func(kind string, state membership.Snapshot) {
		t.Helper()
		change := events.Change{ID: kind, Type: kind, RoomCode: code, State: state}
		if err := publisher.Publish(ctx, change); err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			ok := check()
			mu.Unlock()
			if ok {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("membership change did not reach Core through RabbitMQ")
	}
	// The real outbox publisher sends changes from the HTTP service to RabbitMQ.
	waitFor(func() bool { return sessions["event-guest"] != nil })
	state, err = remote.Add(code, "event-guest", "Renamed")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool { return sessions["event-guest"].Name == "Renamed" })
	_, err = remote.Remove(code, "host", state.Members["event-guest"].ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool { return sessions["event-guest"] == nil })
	// A duplicate delayed add must not resurrect the removed guest.
	publish("member.added", state)
	// Wait for an acknowledged newer marker rather than relying on arbitrary sleep.
	state, err = remote.Add(code, "host", "Host renamed")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool { return sessions["host"].Name == "Host renamed" })
	mu.Lock()
	defer mu.Unlock()
	if sessions["event-guest"] != nil {
		t.Fatal("duplicate delivery resurrected guest")
	}
}
