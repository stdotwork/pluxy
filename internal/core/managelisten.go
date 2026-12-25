package core

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
)

type listenMove struct {
	want      string
	bound     string
	oldBound  string
	oldListen string
	opened    bool
	swapped   bool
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
		listen := c.listeners.Listen
		switch {
		case mv.oldBound != "" && overlaps(mv.oldBound, want):
			mv.swapped = true
			listen = func(addr string) (string, error) { return c.listeners.Swap(mv.oldBound, addr) }
		case c.boundOnPort(want) != "":
			return nil, nil
		default:
			mv.opened = true
		}
		var err error
		if bound, err = listen(want); errors.Is(err, errors.ErrUnsupported) {
			return nil, nil
		} else if err != nil {
			return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf("cannot listen on %s: %v", want, err)}
		}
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
	if mv.swapped {
		if _, err := c.listeners.Swap(mv.bound, mv.oldBound); err != nil {
			log.Printf("still listening on %s, not %s again: %v", mv.bound, mv.oldBound, err)
		}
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
	if mv.oldBound != "" && !mv.swapped {
		_ = c.listeners.Close(mv.oldBound)
	}
	log.Printf("listening on %s (was %s)", mv.bound, mv.oldBound)
}

func overlaps(a, b string) bool {
	ha, _, errA := net.SplitHostPort(a)
	hb, _, errB := net.SplitHostPort(b)
	return errA == nil && errB == nil && samePort(a, b) && (everyHost(ha) || everyHost(hb))
}
