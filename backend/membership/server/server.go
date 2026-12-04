// Package server provides the membership service's HTTP API and durable storage.
package server

import (
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/FullStackKlerant/musicjam/backend/membership"
)

var validCode = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Server struct {
	mu      sync.RWMutex
	groups  map[string]*membership.Registry
	dataDir string
}

func New(dataDir string) (*Server, error) {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	server := &Server{groups: map[string]*membership.Registry{}, dataDir: dataDir}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "membership_") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		code := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), "membership_"), ".json")
		if !validCode.MatchString(code) {
			return nil, fmt.Errorf("invalid membership filename")
		}
		data, err := os.ReadFile(filepath.Join(dataDir, entry.Name()))
		if err != nil {
			return nil, err
		}
		var snapshot membership.Snapshot
		if err = json.Unmarshal(data, &snapshot); err != nil {
			return nil, fmt.Errorf("invalid membership file %s", entry.Name())
		}
		registry, err := restore(snapshot)
		if err != nil {
			return nil, fmt.Errorf("invalid membership file %s: %w", entry.Name(), err)
		}
		server.groups[code] = registry
	}
	return server, nil
}

func newID() string {
	var value [16]byte
	crand.Read(value[:])
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
}

func restore(state membership.Snapshot) (*membership.Registry, error) {
	if state.HostID == "" || len(state.HostID) > 256 {
		return nil, errors.New("invalid host")
	}
	if _, ok := state.Members[state.HostID]; !ok {
		return nil, errors.New("host is missing")
	}
	ids := map[string]bool{}
	for userID, member := range state.Members {
		if userID == "" || len(userID) > 256 {
			return nil, errors.New("invalid user ID")
		}
		// Old room files may predate mandatory names. Only new joins enforce the
		// current name limit; migration preserves existing names and identities.
		member.Name = strings.TrimSpace(member.Name)
		if member.Name == "" {
			member.Name = "(no name)"
		}
		if member.ID == "" {
			member.ID = newID()
		}
		if ids[member.ID] {
			return nil, errors.New("duplicate public member ID")
		}
		ids[member.ID] = true
		state.Members[userID] = member
	}
	return membership.Restore(state.HostID, state.Members, newID), nil
}

func snapshot(registry *membership.Registry) membership.Snapshot {
	return membership.Snapshot{HostID: registry.HostID(), Members: registry.Members()}
}

// Persist a complete new version before replacing the in-memory registry.
func (server *Server) commit(code string, registry *membership.Registry) error {
	data, err := json.MarshalIndent(snapshot(registry), "", "  ")
	if err != nil {
		return err
	}
	file := filepath.Join(server.dataDir, "membership_"+code+".json")
	if err = os.WriteFile(file+".tmp", data, 0600); err != nil {
		return err
	}
	if err = os.Rename(file+".tmp", file); err != nil {
		return err
	}
	server.groups[code] = registry
	return nil
}

func writeJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func readJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return false
	}
	return true
}

func (server *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, map[string]string{"status": "ok"}) })
	mux.HandleFunc("PUT /rooms/{code}", server.bootstrap)
	mux.HandleFunc("POST /rooms/{code}/members", server.add)
	mux.HandleFunc("GET /rooms/{code}/members", server.list)
	mux.HandleFunc("DELETE /rooms/{code}/members/{member}", server.remove)
	mux.HandleFunc("POST /rooms/{code}/authorize", server.authorize)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/rooms/") {
			code := strings.Split(strings.TrimPrefix(r.URL.Path, "/rooms/"), "/")[0]
			if !validCode.MatchString(code) {
				http.Error(w, "invalid room code", 400)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func (server *Server) bootstrap(w http.ResponseWriter, r *http.Request) {
	var state membership.Snapshot
	if !readJSON(w, r, &state) {
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	code := r.PathValue("code")
	if existing, ok := server.groups[code]; ok {
		if existing.HostID() != state.HostID {
			http.Error(w, "room host conflict", 409)
			return
		}
		writeJSON(w, snapshot(existing))
		return
	}
	registry, err := restore(state)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if err = server.commit(code, registry); err != nil {
		http.Error(w, "could not persist membership", 500)
		return
	}
	writeJSON(w, snapshot(registry))
}

func (server *Server) add(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID string `json:"userId"`
		Name   string `json:"name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	name, err := membership.CleanName(body.Name)
	if err != nil || body.UserID == "" || len(body.UserID) > 256 {
		http.Error(w, "invalid member", 400)
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	code := r.PathValue("code")
	registry, ok := server.groups[code]
	if !ok {
		http.Error(w, "room not found", 404)
		return
	}
	candidate := membership.Restore(registry.HostID(), registry.Members(), newID)
	candidate.Add(body.UserID, name)
	if err = server.commit(code, candidate); err != nil {
		http.Error(w, "could not persist membership", 500)
		return
	}
	writeJSON(w, snapshot(candidate))
}

func (server *Server) list(w http.ResponseWriter, r *http.Request) {
	server.mu.RLock()
	defer server.mu.RUnlock()
	registry, ok := server.groups[r.PathValue("code")]
	if !ok {
		http.Error(w, "room not found", 404)
		return
	}
	writeJSON(w, registry.List())
}

func (server *Server) authorize(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID string `json:"userId"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	server.mu.RLock()
	defer server.mu.RUnlock()
	registry, ok := server.groups[r.PathValue("code")]
	if !ok {
		http.Error(w, "room not found", 404)
		return
	}
	member, ok := registry.Member(body.UserID)
	if !ok {
		http.Error(w, "member not found", 404)
		return
	}
	writeJSON(w, member)
}

func (server *Server) remove(w http.ResponseWriter, r *http.Request) {
	server.mu.Lock()
	defer server.mu.Unlock()
	code := r.PathValue("code")
	registry, ok := server.groups[code]
	if !ok {
		http.Error(w, "room not found", 404)
		return
	}
	if !registry.IsHost(r.Header.Get("X-Actor-ID")) {
		http.Error(w, "only the host can remove members", 403)
		return
	}
	candidate := membership.Restore(registry.HostID(), registry.Members(), newID)
	removed, err := candidate.Remove(r.PathValue("member"))
	if errors.Is(err, membership.ErrMemberNotFound) {
		http.Error(w, err.Error(), 404)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if err = server.commit(code, candidate); err != nil {
		http.Error(w, "could not persist membership", 500)
		return
	}
	writeJSON(w, membership.Removal{State: snapshot(candidate), UserID: removed.UserID, Name: removed.Name})
}
