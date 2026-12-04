package main

import (
	"context"
	"log"
	"os"

	"github.com/FullStackKlerant/musicjam/backend/membership/events"
)

func startMembershipSubscription(ctx context.Context) {
	if endpoint := os.Getenv("RABBITMQ_URL"); endpoint != "" {
		go events.Subscribe(ctx, endpoint, applyMembershipChange)
	}
}

// HTTP replies and events carry the same monotonic per-room revision. An older
// queued event must never restore a guest removed by a newer HTTP reply.
func applyMembershipChange(change events.Change) error {
	mu.Lock()
	defer mu.Unlock()
	rm := rooms[change.RoomCode]
	if rm == nil {
		return nil
	} // Membership events cannot create a Jam room.
	if !rm.RestoreMembership(change.State) {
		return nil
	}
	for userID, session := range sessions {
		if session.RoomCode != change.RoomCode {
			continue
		}
		member, exists := rm.Member(userID)
		if !exists {
			delete(sessions, userID)
			continue
		}
		session.Name, session.IsHost = member.Name, member.IsHost
	}
	for userID, member := range rm.Members() {
		if sessions[userID] == nil {
			sessions[userID] = &Session{Name: member.Name, IsHost: member.IsHost, RoomCode: change.RoomCode}
		}
	}
	releaseRoomRequests(rm)
	rm.Save()
	log.Printf("consumed %s for room %s (revision %d)", change.Type, change.RoomCode, change.State.Revision)
	return nil
}
