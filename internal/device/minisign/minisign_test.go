package minisign

import (
	"errors"
	"testing"
)

// Made with the original program (the example of its documentation).
const (
	theirKey = "RWQf6LRCGA9i53mlYecO4IzT51TGPpvWucNSCh1CBM0QTaLn73Y7GFO3"
	theirSig = `untrusted comment: signature from minisign secret key
RUQf6LRCGA9i559r3g7V1qNyJDApGip8MfqcadIgT9CuhV3EMhHoN1mGTkUidF/z7SrlQgXdy8ofjb7bNJJylDOocrCo8KLzZwo=
trusted comment: timestamp:1633700835	file:test	prehashed
wLMDjy9FLAuxZ3q4NlEvkgtyhrr0gtTu6KC4KBJdITbbOeAi1zBIYo0v4iTgt8jJpIidRJnp94ABQkJAgAooBQ==`
)

func TestSignaturesOfMinisign(t *testing.T) {
	k, err := ParsePublicKey("untrusted comment: minisign public key\n" + theirKey + "\n")
	if err != nil || k.String() != theirKey {
		t.Fatalf("key %q, %v", k, err)
	}
	if c, err := k.Verify([]byte("test"), []byte(theirSig)); err != nil || c != "timestamp:1633700835\tfile:test\tprehashed" {
		t.Fatalf("comment %q, %v", c, err)
	}
	if _, err := k.Verify([]byte("Test"), []byte(theirSig)); !errors.Is(err, ErrSignature) {
		t.Fatalf("another file: %v", err)
	}
}

func TestSignAndVerify(t *testing.T) {
	pub, sec, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if sec, err = ParseSecretKey(sec.Encode() + "\n"); err != nil {
		t.Fatal(err)
	}
	if pub, err = ParsePublicKey(pub.String()); err != nil {
		t.Fatal(err)
	}
	sig, err := sec.Sign([]byte("data"), "version:1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if c, err := pub.Verify([]byte("data"), sig); err != nil || c != "version:1.2.3" {
		t.Fatalf("%q, %v", c, err)
	}
	other, _, _ := NewKey()
	forged := []byte(string(sig[:len(sig)-90]) + "9" + string(sig[len(sig)-89:]))
	for what, f := range map[string]func() error{
		"other data": func() error { _, err := pub.Verify([]byte("Data"), sig); return err },
		"other key":  func() error { _, err := other.Verify([]byte("data"), sig); return err },
		"comment":    func() error { _, err := pub.Verify([]byte("data"), forged); return err },
		"nothing":    func() error { _, err := pub.Verify([]byte("data"), nil); return err },
	} {
		if err := f(); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := sec.Sign(nil, "two\nlines"); err == nil {
		t.Error("a comment of two lines was signed")
	}
}
