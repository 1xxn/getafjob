package app

import (
	"slices"
	"testing"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/operator"
)

// The console offers a rule for every system the leases know, and only rules they know.
func TestDeviceRulesFitTheSystems(t *testing.T) {
	var keys []string
	for _, s := range application.Systems {
		keys = append(keys, s.Key)
	}
	if !slices.Equal(keys, operator.Systems) {
		t.Errorf("operator.Systems = %v, want %v", operator.Systems, keys)
	}
	for i, r := range application.DeviceRules {
		if operator.DeviceRules[i] != string(r) {
			t.Errorf("rule %q is %q in the settings", r, operator.DeviceRules[i])
		}
	}
}
