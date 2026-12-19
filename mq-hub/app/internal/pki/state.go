package pki

import "time"

// State classifies a leaf against the 2/3-lifetime renewal policy.
type State int

const (
	StateMissing State = iota
	StateFresh
	StateNearExpiry
	StateExpired
	StateCorrupt
)

func (s State) String() string {
	switch s {
	case StateMissing:
		return "missing"
	case StateFresh:
		return "fresh"
	case StateNearExpiry:
		return "near_expiry"
	case StateExpired:
		return "expired"
	case StateCorrupt:
		return "corrupt"
	default:
		return "unknown"
	}
}

// ClassifyRemaining classifies a certificate against renewAtFraction of its lifetime.
func ClassifyRemaining(notBefore, notAfter, now time.Time, renewAtFraction float64) State {
	if now.After(notAfter) || now.Equal(notAfter) {
		return StateExpired
	}
	total := notAfter.Sub(notBefore)
	if total <= 0 {
		return StateExpired
	}
	elapsed := now.Sub(notBefore)
	if float64(elapsed)/float64(total) >= renewAtFraction {
		return StateNearExpiry
	}
	return StateFresh
}
