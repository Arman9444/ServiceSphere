package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// PasswordHasher hashes passwords with Argon2id and encodes the result in the
// PHC string format, which stores the parameters next to the hash:
//
//	$argon2id$v=19$m=65536,t=1,p=4$<salt b64>$<hash b64>
//
// Storing parameters lets us raise the cost later: NeedsRehash reports old
// hashes, which are upgraded transparently at the next successful login.
type PasswordHasher struct {
	Memory      uint32 // KiB
	Iterations  uint32
	Parallelism uint8
	SaltLen     uint32
	KeyLen      uint32

	dummyOnce sync.Once
	dummy     string
}

func NewPasswordHasher(memoryKiB, iterations uint32, parallelism uint8) *PasswordHasher {
	return &PasswordHasher{Memory: memoryKiB, Iterations: iterations, Parallelism: parallelism, SaltLen: 16, KeyLen: 32}
}

var ErrMismatchedHash = errors.New("password does not match")

func (h *PasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, h.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, h.Iterations, h.Memory, h.Parallelism, h.KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.Memory, h.Iterations, h.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

type phcParams struct {
	memory      uint32
	iterations  uint32
	parallelism uint8
	salt, key   []byte
}

func parsePHC(encoded string) (*phcParams, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return nil, errors.New("invalid argon2id hash format")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return nil, errors.New("unsupported argon2 version")
	}
	p := &phcParams{}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.iterations, &p.parallelism); err != nil {
		return nil, errors.New("invalid argon2 parameters")
	}
	var err error
	if p.salt, err = base64.RawStdEncoding.DecodeString(parts[4]); err != nil {
		return nil, err
	}
	if p.key, err = base64.RawStdEncoding.DecodeString(parts[5]); err != nil {
		return nil, err
	}
	return p, nil
}

// Verify compares in constant time to avoid leaking information through timing.
func (h *PasswordHasher) Verify(password, encoded string) error {
	p, err := parsePHC(encoded)
	if err != nil {
		return err
	}
	other := argon2.IDKey([]byte(password), p.salt, p.iterations, p.memory, p.parallelism, uint32(len(p.key)))
	if subtle.ConstantTimeCompare(p.key, other) != 1 {
		return ErrMismatchedHash
	}
	return nil
}

// NeedsRehash reports whether encoded was produced with weaker parameters than h.
func (h *PasswordHasher) NeedsRehash(encoded string) bool {
	p, err := parsePHC(encoded)
	if err != nil {
		return true
	}
	return p.memory < h.Memory || p.iterations < h.Iterations || p.parallelism != h.Parallelism
}

// dummyVerify lets login spend the same time for unknown emails as for wrong
// passwords, so attackers cannot discover which emails are registered.
func (h *PasswordHasher) dummyVerify(password string) {
	h.dummyOnce.Do(func() { h.dummy, _ = h.Hash("timing-equaliser-not-a-password") })
	_ = h.Verify(password, h.dummy)
}
