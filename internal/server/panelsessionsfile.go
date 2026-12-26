package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/management"
)

const panelSessionsVersion = 1

type panelSessionsKey struct {
	generation [sha256.Size]byte
	hash       string
}

type keptPanelSession struct {
	Token string                  `json:"token"`
	Local bool                    `json:"local,omitempty"`
	View  management.PanelSession `json:"view"`
}

type keptPanelSessions struct {
	Version  int                `json:"v"`
	KeyHash  string             `json:"key_hash"`
	Sessions []keptPanelSession `json:"sessions"`
}

func (m *Management) KeepPanelSessions(path string) { m.sessions.path = path }

func (s *panelSessions) load(generation [sha256.Size]byte) {
	if s.loaded {
		return
	}
	s.loaded = true
	if s.path == "" {
		return
	}
	b, err := private.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var kept keptPanelSessions
	if err == nil {
		err = json.Unmarshal(b, &kept)
	}
	if err == nil && kept.Version != panelSessionsVersion {
		err = fmt.Errorf("version %d of the file is not known", kept.Version)
	}
	if err != nil {
		log.Printf("panel sessions: %s cannot be read, so every browser has to sign in again: %v", s.path, err)
		return
	}
	now := time.Now()
	for _, k := range kept.Sessions {
		token, err := hex.DecodeString(k.Token)
		if err != nil || len(token) != sha256.Size || !k.View.Expires.After(now) {
			continue
		}
		s.active = append(s.active, newPanelSession(k.View, [sha256.Size]byte(token), generation, k.Local))
	}
	if len(s.active) == 0 {
		return
	}
	if !KeyMatches(kept.KeyHash, hex.EncodeToString(generation[:])) {
		for _, p := range s.active {
			p.end()
		}
		s.active = nil
		s.saveOrLog(generation)
		return
	}
	s.keptBy = panelSessionsKey{generation: generation, hash: kept.KeyHash}
}

func (s *panelSessions) save(generation [sha256.Size]byte) error {
	if s.path == "" {
		return nil
	}
	err := s.write(generation)
	if err == nil {
		return nil
	}
	if removed := os.Remove(s.path); removed != nil && !errors.Is(removed, fs.ErrNotExist) {
		return errors.Join(err, removed)
	}
	log.Printf("panel sessions: could not be saved, so browsers have to sign in again when pluxy restarts: %v", err)
	return nil
}

func (s *panelSessions) saveOrLog(generation [sha256.Size]byte) {
	if err := s.save(generation); err != nil {
		log.Printf("panel sessions: %v", err)
	}
}

func (s *panelSessions) write(generation [sha256.Size]byte) error {
	if s.keptBy.hash == "" || s.keptBy.generation != generation {
		hash, err := HashKey(hex.EncodeToString(generation[:]))
		if err != nil {
			return err
		}
		s.keptBy = panelSessionsKey{generation: generation, hash: hash}
	}
	kept := keptPanelSessions{Version: panelSessionsVersion, KeyHash: s.keptBy.hash, Sessions: []keptPanelSession{}}
	for _, p := range s.active {
		kept.Sessions = append(kept.Sessions, keptPanelSession{Token: hex.EncodeToString(p.token[:]), Local: p.local, View: p.view})
	}
	b, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	return private.WritePath(s.path, b, private.WriteOptions{Mode: private.FileMode})
}
