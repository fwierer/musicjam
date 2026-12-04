package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/FullStackKlerant/musicjam/backend/membership"
	membershipclient "github.com/FullStackKlerant/musicjam/backend/membership/client"
	"github.com/FullStackKlerant/musicjam/backend/room"
)

// Unset means explicit in-process mode for native development and unit tests.
// A configured but unavailable service never falls back to local permissions.
func remoteMembership() *membershipclient.Client {
	endpoint := strings.TrimSpace(os.Getenv("MEMBERSHIP_URL"))
	if endpoint == "" {
		return nil
	}
	return membershipclient.New(endpoint)
}

func syncMembershipRooms(rooms map[string]*room.Room) error {
	service := remoteMembership()
	if service == nil {
		return nil
	}
	for code, rm := range rooms {
		state, err := service.Bootstrap(code, rm.MembershipSnapshot())
		if err != nil {
			return fmt.Errorf("could not restore room membership: %w", err)
		}
		rm.RestoreMembership(state)
	}
	return nil
}

func membershipError(w http.ResponseWriter, err error) {
	var apiError *membershipclient.APIError
	if errors.As(err, &apiError) && (apiError.Status == 400 || apiError.Status == 403 || apiError.Status == 404 || apiError.Status == 409) {
		http.Error(w, "membership action rejected", apiError.Status)
		return
	}
	http.Error(w, "membership service unavailable", http.StatusServiceUnavailable)
}

func authorizeMembership(w http.ResponseWriter, userID string, session *Session) bool {
	service := remoteMembership()
	if service == nil {
		return true
	}
	member, err := service.Authorize(session.RoomCode, userID)
	if err != nil {
		var apiError *membershipclient.APIError
		if errors.As(err, &apiError) && apiError.Status == 404 {
			http.Error(w, "no active membership", http.StatusUnauthorized)
		} else {
			http.Error(w, "membership service unavailable", http.StatusServiceUnavailable)
		}
		return false
	}
	session.Name, session.IsHost = member.Name, member.IsHost
	return true
}

func checkRequesterMembership(code, userID string) error {
	if service := remoteMembership(); service != nil {
		_, err := service.Authorize(code, userID)
		return err
	}
	return nil
}

func addRoomMember(rm *room.Room, userID, name string) error {
	if service := remoteMembership(); service != nil {
		state, err := service.Add(rm.Code(), userID, name)
		if err != nil {
			return err
		}
		rm.RestoreMembership(state)
		rm.Save()
	} else {
		rm.AddMember(userID, name)
	}
	return nil
}

func removeMember(rm *room.Room, actor, memberID string) (membership.Member, error) {
	if service := remoteMembership(); service != nil {
		removed, err := service.Remove(rm.Code(), actor, memberID)
		if err != nil {
			return membership.Member{}, err
		}
		rm.RestoreMembership(removed.State)
		rm.Save()
		return membership.Member{ID: memberID, UserID: removed.UserID, Name: removed.Name}, nil
	}
	return rm.RemoveMember(memberID)
}
