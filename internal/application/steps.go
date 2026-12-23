package application

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
)

// Sealer encrypts with the user's own key.
type Sealer interface {
	Seal(ctx context.Context, userID uuid.UUID, purpose string, plaintext []byte) ([]byte, error)
	Open(ctx context.Context, userID uuid.UUID, purpose string, ciphertext []byte) ([]byte, error)
}

// filledMark stands for a value in the outline of a step.
const filledMark = "x"

// Outline is what stays readable of a step's page data: the fields without labels, options and values, only whether
// they are filled in, and the sources of the values. Data it cannot read gives an empty outline.
func Outline(data []byte) []byte {
	type field struct {
		ID       string `json:"id"`
		Kind     string `json:"kind,omitempty"`
		Required bool   `json:"required,omitempty"`
		Value    string `json:"value,omitempty"`
		Invalid  bool   `json:"invalid,omitempty"`
	}
	type filled struct {
		ID     string `json:"field_id"`
		Source string `json:"source"`
	}
	var d struct {
		Fields []field  `json:"fields,omitempty"`
		Filled []filled `json:"filled,omitempty"`
		Errors []string `json:"errors,omitempty"`
	}
	if json.Unmarshal(data, &d) != nil {
		return []byte("{}")
	}
	for i := range d.Fields {
		if strings.TrimSpace(d.Fields[i].Value) != "" {
			d.Fields[i].Value = filledMark
		}
	}
	for i := range d.Errors {
		d.Errors[i] = filledMark
	}
	b, err := json.Marshal(d)
	if err != nil {
		return []byte("{}")
	}
	return b
}
