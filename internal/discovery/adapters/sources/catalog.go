package sources

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed catalog.json
var catalogJSON []byte

// Catalog returns the built-in boards: tech employers with remote or Germany jobs, each checked against its live
// API (TestCatalog, nightly). Google, Apple and amazon.jobs are sources of their own (NewGoogle, NewApple, NewAmazon).
func Catalog() ([]Board, error) {
	var c struct {
		Boards []Board `json:"boards"`
	}
	if err := json.Unmarshal(catalogJSON, &c); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return c.Boards, nil
}
