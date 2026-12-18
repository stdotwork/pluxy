package core

import (
	"fmt"
	"log"
	"net/http"
)

type listenMove struct {
	want      string
	bound     string
	oldBound  string
	oldListen string
	opened    bool
	hadTaken  bool
}

func (c *Core) prepareListen(want string) (*listenMove, error) {
	if c.listeners == nil || c.inheritedListen.Load() {
		return nil, nil
	}
	running, _ := c.setupCoreTarget()
	mv := &listenMove{want: want, oldListen: c.Config().Listen, hadTaken: c.takenAddress(want)}
	bound := c.boundFor(want)
	if sameAddress(want, running) {
		if bound == "" || want == mv.oldListen {
			return nil, nil
		}
		mv.bound, mv.oldBound = bound, bound
		c.setTaken(want, bound)
		return mv, nil
	}
	mv.oldBound = c.boundFor(running)
	if bound == "" {
		if c.boundOnPort(want) != "" {
			return nil, nil
		}
		var err error
		if bound, err = c.listeners.Listen(want); err != nil {
			return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf("cannot listen on %s: %v", want, err)}
		}
		mv.opened = true
	}
	mv.bound = bound
	c.setTaken(want, bound)
	return mv, nil
}

func (c *Core) abandonListen(mv *listenMove) {
	if mv == nil {
		return
	}
	if !mv.hadTaken {
		c.setTaken(mv.want, "")
	}
	if mv.opened {
		_ = c.listeners.Close(mv.bound)
	}
}

func (c *Core) finishListen(mv *listenMove) {
	if mv == nil || mv.oldBound == mv.bound {
		return
	}
	if mv.oldListen != mv.want {
		c.setTaken(mv.oldListen, "")
	}
	c.SetListenAddr(mv.bound)
	c.SetListenWanted(mv.want)
	if mv.oldBound != "" {
		_ = c.listeners.Close(mv.oldBound)
	}
	log.Printf("listening on %s (was %s)", mv.bound, mv.oldBound)
}
