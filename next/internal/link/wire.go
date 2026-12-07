package link

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"time"
)

const (
	Prefix        = "/v0/link/"
	WellKnown     = "/.well-known/pluxy"
	requestsPath  = Prefix + "requests"
	connectPath   = Prefix + "connect"
	devicePath    = Prefix + "device"
	pingEvery     = 30 * time.Second
	downAfter     = 90 * time.Second
	requestFor    = 10 * time.Minute
	defaultOpen   = 10 * time.Minute
	maxOpen       = time.Hour
	longPoll      = 25 * time.Second
	pollAtLeast   = time.Second
	helloWithin   = 10 * time.Second
	maxPending    = 16
	maxPendingPer = 4
	maxName       = 64
	maxReason     = 300
	maxBody       = 4 << 10
	maxMessage    = 64 << 10
)

const (
	msgHello    = "hello"
	msgPing     = "ping"
	msgPong     = "pong"
	msgUnlinked = "unlinked"
)

type Self struct {
	CoreID  string
	Name    string
	Version string
	OS      string
}

type message struct {
	Type    string `json:"type"`
	CoreID  string `json:"core_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	OS      string `json:"os,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

type askBody struct {
	CoreID  string `json:"core_id"`
	Name    string `json:"name"`
	OS      string `json:"os,omitempty"`
	Version string `json:"version,omitempty"`
}

type askReply struct {
	ID        string    `json:"id"`
	Secret    string    `json:"secret"`
	Match     string    `json:"match"`
	ExpiresAt time.Time `json:"expires_at"`
}

const (
	answerPending  = "pending"
	answerApproved = "approved"
	answerDeclined = "declined"
)

type answer struct {
	State  string `json:"state"`
	Token  string `json:"token,omitempty"`
	CoreID string `json:"core_id,omitempty"`
	Name   string `json:"name,omitempty"`
}

func randomText(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func wordy(s string, most int) bool {
	if s == "" || len(s) > most {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func hashOf(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:])
}
