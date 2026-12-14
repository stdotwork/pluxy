package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/buildinfo"
	"github.com/stdotwork/pluxy/next/internal/core"
	"github.com/stdotwork/pluxy/next/internal/selfupdate"
)

var (
	trialSettle = time.Minute
	trialRetry  = 5 * time.Second
)

type updateTrial struct {
	trial   *selfupdate.Trial
	version string

	once      sync.Once
	mu        sync.Mutex
	addr      string
	secure    bool
	confirmed bool
	ended     bool
}

func startUpdateTrial(o serveOptions) (*updateTrial, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, nil
	}
	version, _, _ := buildinfo.Get()
	trial, undone, err := selfupdate.Start(context.Background(), program, version)
	if err != nil {
		log.Printf("pluxy update: %v", err)
		return nil, nil
	}
	if undone == nil {
		if trial == nil {
			return nil, nil
		}
		return &updateTrial{trial: trial, version: version}, nil
	}
	reason := fmt.Sprintf("pluxy %s stopped before it had run for %s after the update", undone.From, humanSpan(trialSettle))
	log.Printf("warning: %s, so pluxy put %s back in place and starts it", reason, undone.To)
	core.RecordUndone(o.configPath, *undone, reason)
	return nil, relaunch(program, o.configPath)
}

func (u *updateTrial) serving(addr string, secure bool) {
	if u == nil {
		return
	}
	u.mu.Lock()
	u.addr, u.secure = addr, secure
	u.mu.Unlock()
	u.once.Do(func() { go u.watch(trialSettle, trialRetry) })
}

func (u *updateTrial) watch(settle, retry time.Duration) {
	wait := settle
	for {
		time.Sleep(wait)
		wait = retry
		u.mu.Lock()
		addr, secure, ended := u.addr, u.secure, u.ended
		u.mu.Unlock()
		if ended {
			return
		}
		if core.CheckAnswers(context.Background(), addr, secure) != nil {
			continue
		}
		u.mu.Lock()
		if !u.ended {
			if err := u.trial.Confirm(); err != nil {
				log.Printf("pluxy update: %v", err)
			} else {
				u.confirmed = true
				log.Printf("pluxy %s has run for %s since the update, so it stays", u.version, humanSpan(settle))
			}
		}
		u.mu.Unlock()
		return
	}
}

func (u *updateTrial) stopped() {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.ended = true
	if !u.confirmed {
		if err := u.trial.Release(); err != nil {
			log.Printf("pluxy update: %v", err)
		}
	}
}
