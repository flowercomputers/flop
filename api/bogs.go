package api

import "time"

// A bog as the panel shows it: everything spade keeps about one bog name in
// an organization (its deployment, kept data, keys, access mode).
type Bog struct {
	Name string `json:"name"`
	// Status is the deployment's (Deployment.Status), or "not deployed"
	Status     string      `json:"status"`
	Healthy    bool        `json:"healthy"`
	URL        string      `json:"url,omitempty"`
	Deployment *Deployment `json:"deployment,omitempty"` // the current one
	// Build is the build that made the deployment's image, when spade built it
	Build        *Build     `json:"build,omitempty"`
	LastDeployAt *time.Time `json:"last_deploy_at,omitempty"`
	Data         *BogVolume `json:"data,omitempty"` // its kept data volume
	Keys         int        `json:"keys"`
	Access       AccessMode `json:"access"`
	// Advice is what to do about something that is not yet a failure, such
	// as data nearly full
	Advice []string `json:"advice,omitempty"`
	// Moving is the bog's move between sleepy and a box of its own, while it
	// is under way (Status says "moving to ..." meanwhile)
	Moving *BogMoving `json:"moving,omitempty"`
}

// BogMoving is a move under way: where the bog is going, and how far it has
// got. Deployment is the one it is leaving while it copies, and the one on
// the other side once it starts there.
type BogMoving struct {
	To        string    `json:"to"`             // the tier: standard (a box of its own) or sandbox (sleepy)
	Size      string    `json:"size,omitempty"` // the size it is moving to, by name
	Phase     string    `json:"phase"`          // MoveCopying, then MoveStarting
	StartedAt time.Time `json:"started_at"`
}

const (
	// MoveCopying: the bog is stopped, and its data is being copied off the
	// side it is leaving
	MoveCopying = "copying"
	// MoveStarting: its deployment is on the other side, starting from the
	// copy. The move is over once it is healthy there; if it does not get
	// healthy, it moves back.
	MoveStarting = "starting"
)

// GET /api/v1/bogs, by name
type ListBogsResponse struct {
	Bogs []Bog `json:"bogs"`
}

// BogNotDeployed is a bog's status when nothing runs it (its data, keys or
// settings are kept).
const BogNotDeployed = "not deployed"

// Status is a deployment's state in a word or two, the first thing that
// stands between it and serving.
func (d Deployment) Status() string {
	switch {
	case d.DesiredState == DesiredDeleted:
		return "deleting"
	case d.ControlError != "", d.BoxError != "":
		return "blocked"
	case d.BoxState == BoxLaunching:
		return "launching box"
	case d.BoxState == BoxBooting:
		return "box booting"
	case d.BoxState == BoxMoving:
		return "moving box"
	case d.VolumeState == VolumePending:
		return "volume pending"
	case d.Observed == nil:
		return "pending"
	default:
		return string(d.Observed.State)
	}
}
