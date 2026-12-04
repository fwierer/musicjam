package membership

// Snapshot is an internal persistence/transport format. Members are keyed by
// secret session IDs, so snapshots must never be returned by browser-facing APIs.
type Snapshot struct {
	Revision uint64            `json:"revision,omitempty"`
	HostID   string            `json:"host_id"`
	Members  map[string]Member `json:"members"`
}

type Removal struct {
	State  Snapshot `json:"state"`
	UserID string   `json:"removed_user_id"`
	Name   string   `json:"removed_name"`
}
