package sources

import (
	"errors"
	"testing"

	"github.com/1xxn/getafjob/internal/discovery"
)

func TestPageInsteadOfData(t *testing.T) {
	for body, want := range map[string]string{"\n <!DOCTYPE html><title>One moment</title>": BotCheck, `{"total": `: "decode"} {
		var out struct{ Total int }
		var se *discovery.SourceError
		if err := decode("workday:muster", []byte(body), &out); !errors.As(err, &se) || se.Code != want {
			t.Errorf("%q: %v, want %s", body, err, want)
		}
	}
}
