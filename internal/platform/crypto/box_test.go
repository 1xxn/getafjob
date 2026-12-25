package crypto_test

import (
	"bytes"
	"testing"

	"github.com/1xxn/getafjob/internal/platform/crypto"
)

func TestBox(t *testing.T) {
	secret := bytes.Repeat([]byte{7}, 32)
	b, err := crypto.NewBox(secret, "preview")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := b.Seal("state", []byte("Max Mustermann"))
	if err != nil || bytes.Contains(sealed, []byte("Mustermann")) {
		t.Fatalf("not sealed: %v", err)
	}
	if got, err := b.Open("state", sealed); err != nil || string(got) != "Max Mustermann" {
		t.Fatalf("%q, %v", got, err)
	}
	if _, err := b.Open("file", sealed); err == nil {
		t.Error("opens under another name")
	}
	for _, x := range []struct {
		secret  []byte
		purpose string
	}{{secret, "other"}, {bytes.Repeat([]byte{8}, 32), "preview"}} {
		o, err := crypto.NewBox(x.secret, x.purpose)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := o.Open("state", sealed); err == nil {
			t.Error("opens with another secret or purpose")
		}
	}
	if _, err := crypto.NewBox(secret[:16], "preview"); err == nil {
		t.Error("takes a short secret")
	}
}
