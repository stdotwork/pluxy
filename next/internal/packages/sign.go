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

type SignedTimes struct {
	mu    sync.Mutex
	times map[string]int64
	save  func(map[string]int64)
}

func NewSignedTimes(loaded map[string]int64, save func(map[string]int64)) *SignedTimes {
	times := maps.Clone(loaded)
	if times == nil {
		times = map[string]int64{}
	}
	return &SignedTimes{times: times, save: save}
}

func (st *SignedTimes) check(key string, signedAt int64) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if prev, ok := st.times[key]; ok {
		if signedAt < prev {
			return fmt.Errorf("%w: the index was signed at %s, before the copy core read earlier (signed at %s); an older copy can hide packages revoked since, so core refuses it",
				ErrRefused, time.Unix(signedAt, 0).UTC().Format(time.RFC3339), time.Unix(prev, 0).UTC().Format(time.RFC3339))
		}
		if signedAt == prev {
			return nil
		}
	}
	st.times[key] = signedAt
	if st.save != nil {
		st.save(maps.Clone(st.times))
	}
	return nil
}

func FormatPublicKey(k PublicKey) string { return encodeKey(k.id, k.key) }
