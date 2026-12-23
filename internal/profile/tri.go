package profile

import (
	"encoding/json"
	"strings"
)

// Tri is a yes/no fact that also knows "not answered": a form never gets a No nobody gave.
type Tri string

// Values of a Tri.
const (
	Unknown Tri = ""
	Yes     Tri = "yes"
	No      Tri = "no"
)

// ParseTri reads a form value.
func ParseTri(s string) Tri {
	switch t := Tri(strings.TrimSpace(s)); t {
	case Yes, No:
		return t
	default:
		return Unknown
	}
}

// Fact is the value the planner uses: "true", "false" or "" when not answered.
func (t Tri) Fact() string { return map[Tri]string{Yes: "true", No: "false"}[t] }

// UnmarshalJSON also reads the booleans stored before a fact could be unanswered: false meant either, so it counts
// as not answered.
func (t *Tri) UnmarshalJSON(b []byte) error {
	var yes bool
	if json.Unmarshal(b, &yes) == nil {
		*t = map[bool]Tri{true: Yes, false: Unknown}[yes]
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*t = ParseTri(s)
	return nil
}
