package packages

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	SignatureSuffix = ".sig"
	OfficialKeyName = "pluxy"
	maxSignature    = 4 << 10
	keyIDSize       = 8
	pubPrefix       = "untrusted comment: pluxy public key "
	secretPrefix    = "untrusted comment: pluxy-pack secret key "
	sigComment      = "untrusted comment: pluxy index signature"
	trustedPrefix   = "trusted comment: "
)

var (
	algorithm    = []byte("Ed")
	secretMarker = []byte("Sk")
)

const OfficialKey = ""

var keyNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

type TrustedKey struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

type PublicKey struct {
	Name     string
	Official bool
	id       [keyIDSize]byte
	key      ed25519.PublicKey
}

func (k PublicKey) ID() string { return keyID(k.id) }

func keyID(id [keyIDSize]byte) string {
	r := id
	slices.Reverse(r[:])
	return strings.ToUpper(hex.EncodeToString(r[:]))
}

func ValidKeyName(name string) bool { return keyNamePattern.MatchString(name) }

func ParsePublicKey(name, text string) (PublicKey, error) {
	if !ValidKeyName(name) {
		return PublicKey{}, fmt.Errorf("key name %q must be 1 to 32 lower-case letters, digits, '.', '_' or '-', starting with a letter or digit", name)
	}
	line := strings.TrimSpace(text)
	if lines := strings.Split(line, "\n"); len(lines) == 2 && strings.HasPrefix(lines[0], "untrusted comment:") {
		line = strings.TrimSpace(lines[1])
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(line)
	if err == nil && len(raw) > 2 && bytes.Equal(raw[:2], secretMarker) {
		return PublicKey{}, fmt.Errorf("key %s is a secret key: give the public key, the .pub file pluxy-pack -keygen wrote, and keep the .key file private", name)
	}
	if err != nil || len(raw) != len(algorithm)+keyIDSize+ed25519.PublicKeySize || !bytes.Equal(raw[:2], algorithm) {
		return PublicKey{}, fmt.Errorf("key %s is not a pluxy public key: give the line pluxy-pack -keygen wrote to the .pub file", name)
	}
	k := PublicKey{Name: name, key: ed25519.PublicKey(raw[2+keyIDSize:])}
	copy(k.id[:], raw[2:2+keyIDSize])
	return k, nil
}

func encodeKey(id [keyIDSize]byte, body []byte) string {
	return encodeWith(algorithm, id, body)
}

func encodeWith(marker []byte, id [keyIDSize]byte, body []byte) string {
	return base64.StdEncoding.EncodeToString(slices.Concat(marker, id[:], body))
}

type KeyPair struct {
	ID     string
	Public string
	Secret string
}

func GenerateKey() (KeyPair, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return KeyPair{}, err
	}
	var id [keyIDSize]byte
	if _, err := rand.Read(id[:]); err != nil {
		return KeyPair{}, err
	}
	name := keyID(id)
	return KeyPair{
		ID:     name,
		Public: pubPrefix + name + "\n" + encodeKey(id, pub) + "\n",
		Secret: secretPrefix + name + "; keep this file private\n" + encodeWith(secretMarker, id, priv.Seed()) + "\n",
	}, nil
}

type secretKey struct {
	id   [keyIDSize]byte
	priv ed25519.PrivateKey
}

func (s secretKey) ID() string { return keyID(s.id) }

func parseSecretKey(text []byte) (secretKey, error) {
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], secretPrefix) {
		return secretKey{}, errors.New("not a pluxy-pack secret key: give the .key file pluxy-pack -keygen wrote")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(lines[1]))
	if err != nil || len(raw) != len(secretMarker)+keyIDSize+ed25519.SeedSize || !bytes.Equal(raw[:2], secretMarker) {
		return secretKey{}, errors.New("the secret key file is damaged")
	}
	var s secretKey
	copy(s.id[:], raw[2:2+keyIDSize])
	s.priv = ed25519.NewKeyFromSeed(raw[2+keyIDSize:])
	return s, nil
}

func SecretKeyID(text []byte) (string, error) {
	s, err := parseSecretKey(text)
	if err != nil {
		return "", err
	}
	return s.ID(), nil
}

func Sign(secret, index []byte, file string, now time.Time) ([]byte, error) {
	s, err := parseSecretKey(secret)
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(s.priv, index)
	trusted := "timestamp:" + strconv.FormatInt(now.Unix(), 10) + "\tfile:" + file
	global := ed25519.Sign(s.priv, slices.Concat(sig, []byte(trusted)))
	var b strings.Builder
	b.WriteString(sigComment + "\n")
	b.WriteString(encodeKey(s.id, sig) + "\n")
	b.WriteString(trustedPrefix + trusted + "\n")
	b.WriteString(base64.StdEncoding.EncodeToString(global) + "\n")
	return []byte(b.String()), nil
}

var ErrBadSignature = errors.New("the index does not match its signature")

type signature struct {
	id      [keyIDSize]byte
	sig     []byte
	trusted string
	global  []byte
}

func parseSignature(b []byte) (signature, error) {
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "untrusted comment:") || !strings.HasPrefix(lines[2], trustedPrefix) {
		return signature{}, errors.New("the signature file is not four lines: an untrusted comment, the signature, a trusted comment and its signature")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(lines[1]))
	if err != nil || len(raw) != len(algorithm)+keyIDSize+ed25519.SignatureSize {
		return signature{}, errors.New("the signature line is not a signature")
	}
	if !bytes.Equal(raw[:2], algorithm) {
		return signature{}, fmt.Errorf("the signature uses the algorithm %q; core reads only Ed25519 signatures of the whole file (%q)", raw[:2], algorithm)
	}
	global, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(lines[3]))
	if err != nil || len(global) != ed25519.SignatureSize {
		return signature{}, errors.New("the trusted comment's signature is not a signature")
	}
	s := signature{sig: raw[2+keyIDSize:], trusted: strings.TrimPrefix(lines[2], trustedPrefix), global: global}
	copy(s.id[:], raw[2:2+keyIDSize])
	return s, nil
}

func (s signature) keyID() string { return keyID(s.id) }

func (s signature) file() string {
	for field := range strings.SplitSeq(s.trusted, "\t") {
		if name, ok := strings.CutPrefix(field, "file:"); ok {
			return name
		}
	}
	return ""
}

func VerifyFile(k PublicKey, body, sig []byte, name string) error {
	if len(sig) > maxSignature {
		return errors.New("the signature file is larger than a signature")
	}
	s, err := parseSignature(sig)
	if err != nil {
		return err
	}
	if s.id != k.id {
		return fmt.Errorf("the signature is by the key %s, not by %s (%s)", s.keyID(), k.Name, k.ID())
	}
	if err := s.verify(k, body); err != nil {
		return fmt.Errorf("%w: %s was changed after it was signed, or the signature is damaged", err, name)
	}
	if got := s.file(); got != name {
		return fmt.Errorf("the signature is of a file named %q, not %s", got, name)
	}
	return nil
}

func (s signature) verify(k PublicKey, index []byte) error {
	if s.id != k.id || !ed25519.Verify(k.key, index, s.sig) || !ed25519.Verify(k.key, slices.Concat(s.sig, []byte(s.trusted)), s.global) {
		return ErrBadSignature
	}
	return nil
}

func (s signature) timestamp() (int64, bool) {
	for field := range strings.SplitSeq(s.trusted, "\t") {
		if raw, ok := strings.CutPrefix(field, "timestamp:"); ok {
			t, err := strconv.ParseInt(raw, 10, 64)
			return t, err == nil
		}
	}
	return 0, false
}

const maxSignedAhead = 24 * time.Hour

type SignedAt struct {
	Time  int64  `json:"signed_at"`
	KeyID string `json:"key_id"`
}

type SignedTimes struct {
	mu   sync.Mutex
	seen map[string]SignedAt
	save func(map[string]SignedAt)
}

func NewSignedTimes(loaded map[string]SignedAt, save func(map[string]SignedAt)) *SignedTimes {
	seen := maps.Clone(loaded)
	if seen == nil {
		seen = map[string]SignedAt{}
	}
	return &SignedTimes{seen: seen, save: save}
}

func (st *SignedTimes) pinned(loc string, keys []PublicKey) (SignedAt, PublicKey, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.pinnedLocked(loc, keys)
}

func (st *SignedTimes) pinnedLocked(loc string, keys []PublicKey) (SignedAt, PublicKey, bool) {
	last, ok := st.seen[loc]
	if !ok {
		return SignedAt{}, PublicKey{}, false
	}
	i := slices.IndexFunc(keys, func(k PublicKey) bool { return k.ID() == last.KeyID })
	if i < 0 {
		return SignedAt{}, PublicKey{}, false
	}
	return last, keys[i], true
}

func (st *SignedTimes) Forget(keyID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	n := len(st.seen)
	maps.DeleteFunc(st.seen, func(_ string, s SignedAt) bool { return s.KeyID == keyID })
	if len(st.seen) != n && st.save != nil {
		st.save(maps.Clone(st.seen))
	}
}

func (st *SignedTimes) check(loc string, signed SignedAt, keys []PublicKey) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	last, by, pinned := st.pinnedLocked(loc, keys)
	switch {
	case pinned && signed.Time < last.Time:
		return fmt.Errorf("%w: the index was signed at %s, before the copy core read earlier (signed at %s); an older copy can hide packages revoked since, so core refuses it. "+
			"If the registry really went back to an older index, remove the key %s and add it again (pluxy ext keys remove %s), which forgets the times core read under it",
			ErrRefused, formatUnix(signed.Time), formatUnix(last.Time), by.Name, by.Name)
	case pinned && signed.KeyID != last.KeyID:
		return fmt.Errorf("%w: core read this registry's index signed by the key %s (%s), and this copy is signed by another key (%s); a copy signed by another key can hide packages revoked since, so core refuses it. "+
			"If the registry moved to another key, remove the key %s (pluxy ext keys remove %s)",
			ErrRefused, by.Name, by.ID(), signed.KeyID, by.Name, by.Name)
	case pinned && signed == last, signed.Time > time.Now().Add(maxSignedAhead).Unix():
		return nil
	}
	st.seen[loc] = signed
	if st.save != nil {
		st.save(maps.Clone(st.seen))
	}
	return nil
}

func formatUnix(t int64) string { return time.Unix(t, 0).UTC().Format(time.RFC3339) }

func FormatPublicKey(k PublicKey) string { return encodeKey(k.id, k.key) }
