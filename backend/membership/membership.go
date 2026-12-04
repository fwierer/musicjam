// Package membership manages the participants and host role of one room.
// It has no dependency on rooms, HTTP, Docker or persistence.
package membership

import (
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

const MaxNameLength = 30

var (
	ErrNameRequired   = errors.New("please enter a name")
	ErrNameTooLong    = fmt.Errorf("name can be at most %d characters", MaxNameLength)
	ErrMemberNotFound = errors.New("member not found")
	ErrRemoveHost     = errors.New("the host can't be removed")
)

// UserID is the private session identifier. Only ID is sent to browsers.
type Member struct {
	ID     string `json:"id"`
	UserID string `json:"-"`
	Name   string `json:"name"`
	IsHost bool   `json:"isHost"`
}

func CleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ErrNameRequired
	}
	if utf8.RuneCountInString(name) > MaxNameLength {
		return "", ErrNameTooLong
	}
	return name, nil
}

type Registry struct {
	mu         sync.RWMutex
	hostUserID string
	members    map[string]Member
	newID      func() string
}

// New creates a membership registry and adds its host. The application supplies
// its ID generator; nil uses crypto/rand.Text. Validate names with CleanName first.
func New(hostUserID, hostName string, newID func() string) *Registry {
	registry := Restore(hostUserID, nil, newID)
	registry.Add(hostUserID, hostName)
	return registry
}

// Restore copies a persisted snapshot. Session identities come from map keys and
// roles from hostUserID; neither is trusted from the serialized Member fields.
func Restore(hostUserID string, members map[string]Member, newID func() string) *Registry {
	if newID == nil {
		newID = rand.Text
	}
	registry := &Registry{hostUserID: hostUserID, members: make(map[string]Member, len(members)), newID: newID}
	for userID, member := range members {
		member.UserID = userID
		member.IsHost = registry.IsHost(userID)
		registry.members[userID] = member
	}
	return registry
}

func (registry *Registry) HostID() string { return registry.hostUserID }

func (registry *Registry) IsHost(userID string) bool { return registry.hostUserID == userID }

// Add joins a participant or renames an existing one without changing their public ID.
func (registry *Registry) Add(userID, name string) Member {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	member, exists := registry.members[userID]
	if !exists {
		member = Member{ID: registry.newID(), UserID: userID, IsHost: registry.IsHost(userID)}
	}
	member.Name = name
	registry.members[userID] = member
	return member
}

// Remove accepts the public member ID and never removes the host.
func (registry *Registry) Remove(memberID string) (Member, error) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	for userID, member := range registry.members {
		if member.ID != memberID {
			continue
		}
		if registry.IsHost(userID) {
			return Member{}, ErrRemoveHost
		}
		delete(registry.members, userID)
		return member, nil
	}
	return Member{}, ErrMemberNotFound
}

func (registry *Registry) Member(userID string) (Member, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	member, ok := registry.members[userID]
	return member, ok
}

// Members returns a detached snapshot keyed by private session IDs, for server use only.
func (registry *Registry) Members() map[string]Member {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	members := make(map[string]Member, len(registry.members))
	for userID, member := range registry.members {
		members[userID] = member
	}
	return members
}

// List returns public-facing member values, host first and guests ordered by name.
func (registry *Registry) List() []Member {
	snapshot := registry.Members()
	members := make([]Member, 0, len(snapshot))
	for _, member := range snapshot {
		members = append(members, member)
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].IsHost != members[j].IsHost {
			return members[i].IsHost
		}
		if members[i].Name != members[j].Name {
			return members[i].Name < members[j].Name
		}
		return members[i].ID < members[j].ID
	})
	return members
}
