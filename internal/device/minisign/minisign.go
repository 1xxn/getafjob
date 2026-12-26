// Package minisign signs and checks files in the format of minisign (https://jedisct1.github.io/minisign/), so that the
// signatures of the releases can be checked with that program, too. Secret keys are kept without a password: they live
// in the secrets of the release workflow.
package minisign

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// ErrSignature reports a signature that does not fit the file or the key.
var ErrSignature = errors.New("the signature does not fit")

const (
	untrusted = "untrusted comment: "
	trusted   = "trusted comment: "
)

// PublicKey checks signatures.
type PublicKey struct {
	id  [8]byte
	key ed25519.PublicKey
}

// SecretKey signs.
type SecretKey struct {
	id  [8]byte
	key ed25519.PrivateKey
}

// NewKey returns a new pair of keys.
func NewKey() (PublicKey, SecretKey, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return PublicKey{}, SecretKey{}, err
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	return PublicKey{id, pub}, SecretKey{id, key}, nil
}

// String is the line minisign takes with -P.
func (k PublicKey) String() string {
	return base64.StdEncoding.EncodeToString(append(append([]byte("Ed"), k.id[:]...), k.key...))
}

// ParsePublicKey reads the last line of a public key file, or that line alone.
func ParsePublicKey(text string) (PublicKey, error) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[len(lines)-1]))
	if err != nil || len(b) != 2+8+ed25519.PublicKeySize || string(b[:2]) != "Ed" {
		return PublicKey{}, errors.New("not a public key of minisign")
	}
	k := PublicKey{key: b[10:]}
	copy(k.id[:], b[2:10])
	return k, nil
}

// Encode is the secret key as one line.
func (k SecretKey) Encode() string {
	return base64.StdEncoding.EncodeToString(append(append([]byte{}, k.id[:]...), k.key...))
}

// ParseSecretKey reads what Encode wrote.
func ParseSecretKey(line string) (SecretKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(line))
	if err != nil || len(b) != 8+ed25519.PrivateKeySize {
		return SecretKey{}, errors.New("not a secret key of this program")
	}
	k := SecretKey{key: b[8:]}
	copy(k.id[:], b[:8])
	return k, nil
}

// Sign signs data; the comment is signed with it.
func (k SecretKey) Sign(data []byte, comment string) ([]byte, error) {
	if strings.ContainsAny(comment, "\r\n") {
		return nil, errors.New("a comment of more than one line")
	}
	sum := blake2b.Sum512(data)
	sig := ed25519.Sign(k.key, sum[:])
	all := ed25519.Sign(k.key, append(bytes.Clone(sig), comment...))
	var out bytes.Buffer
	fmt.Fprintf(&out, "%ssignature of a getafjob release\n%s\n%s%s\n%s\n", untrusted,
		base64.StdEncoding.EncodeToString(append(append([]byte("ED"), k.id[:]...), sig...)), trusted, comment, base64.StdEncoding.EncodeToString(all))
	return out.Bytes(), nil
}

// Verify checks data against a signature and returns the signed comment.
func (k PublicKey) Verify(data, signature []byte) (comment string, err error) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(string(signature)), "\r\n", "\n"), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], untrusted) || !strings.HasPrefix(lines[2], trusted) {
		return "", fmt.Errorf("%w: not a signature", ErrSignature)
	}
	b, err := base64.StdEncoding.DecodeString(lines[1])
	if err != nil || len(b) != 2+8+ed25519.SignatureSize || !bytes.Equal(b[2:10], k.id[:]) {
		return "", fmt.Errorf("%w: another key", ErrSignature)
	}
	message := data
	switch string(b[:2]) {
	case "ED":
		sum := blake2b.Sum512(data)
		message = sum[:]
	case "Ed": // the format of old versions, over the file itself
	default:
		return "", fmt.Errorf("%w: unknown format", ErrSignature)
	}
	sig := b[10:]
	all, err := base64.StdEncoding.DecodeString(lines[3])
	comment = strings.TrimPrefix(lines[2], trusted)
	if err != nil || !ed25519.Verify(k.key, message, sig) || !ed25519.Verify(k.key, append(bytes.Clone(sig), comment...), all) {
		return "", ErrSignature
	}
	return comment, nil
}
