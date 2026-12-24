package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/stdotwork/pluxy/management"
)

type pinnedLink struct {
	home     management.LinkHome
	match    string
	linkedAt time.Time
}

func pinLink(s management.LinkStatus) pinnedLink {
	p := pinnedLink{match: s.Match}
	if s.Home != nil {
		p.home = *s.Home
	}
	if s.LinkedAt != nil {
		p.linkedAt = *s.LinkedAt
	}
	return p
}

func (p pinnedLink) is(s management.LinkStatus) bool {
	now := pinLink(s)
	return now.home.CoreID == p.home.CoreID &&
		now.match == p.match &&
		(now.linkedAt.IsZero() || p.linkedAt.IsZero() || now.linkedAt.Equal(p.linkedAt))
}

func (x *invocation) untilAnswered(asked management.LinkStatus) (management.LinkStatus, []byte, error) {
	pinned := pinLink(asked)
	for {
		select {
		case <-x.ctx.Done():
			return asked, nil, x.withdrawOnly(pinned)
		case <-time.After(linkWait):
		}
		var s management.LinkStatus
		body, err := x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &s)
		switch {
		case x.ctx.Err() != nil:
			continue
		case err != nil:
			return asked, nil, err
		case s.State != management.LinkWaiting && s.State != management.LinkLinked:
			if s.Ended != nil && s.Ended.Home != nil && s.Ended.Home.CoreID != pinned.home.CoreID {
				s.Ended = nil
			}
			return s, body, nil
		case !pinned.is(s):
			return asked, nil, x.linkReplaced(pinned, s)
		case s.State == management.LinkLinked:
			return s, body, nil
		}
	}
}

func (x *invocation) homeShown(h management.LinkHome) string {
	return fmt.Sprintf("%s (%s)", x.errCell(h.Name), h.Address)
}

func (x *invocation) linkReplaced(asked pinnedLink, s management.LinkStatus) error {
	now := pinLink(s)
	msg := fmt.Sprintf("the request to link to %s was replaced meanwhile, so this command stopped and gave no account to any home: ", x.homeShown(asked.home))
	sameHome, waits := now.home.CoreID == asked.home.CoreID, s.State == management.LinkWaiting
	switch {
	case sameHome && waits:
		msg += fmt.Sprintf("a later request to that home waits now, with match phrase %s; once it is approved, pluxy link %s --move-accounts <all or id,id> gives accounts", now.match, asked.home.Address)
	case sameHome:
		msg += fmt.Sprintf("a later request linked this pluxy to that home; pluxy link %s --move-accounts <all or id,id> gives accounts", asked.home.Address)
	default:
		is := "is linked to"
		if waits {
			is = "waits for"
		}
		msg += fmt.Sprintf("this pluxy %s %s now; to link to the first one instead, run pluxy unlink, then pluxy link %s", is, x.homeShown(now.home), asked.home.Address)
	}
	return &management.APIError{Status: http.StatusConflict, Code: "conflict", Message: msg}
}

func (x *invocation) withdrawOnly(asked pinnedLink) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	withdrawn := errors.New("stopped waiting: the link request was withdrawn")
	unknown := errors.New("stopped waiting: whether the link request still waits is not known: pluxy link status shows it, and pluxy unlink withdraws it")
	_, err := x.client.Call(ctx, http.MethodDelete, management.OwnLinkRequestPath(asked.match), nil, nil, nil)
	if err == nil {
		return withdrawn
	}
	var refused *management.APIError
	olderCore := errors.As(err, &refused) && (refused.Status == http.StatusNotFound || refused.Status == http.StatusMethodNotAllowed)
	var s management.LinkStatus
	if _, err := x.client.Call(ctx, http.MethodGet, "/link", nil, nil, &s); err != nil {
		return unknown
	}
	ours, home := asked.is(s), x.homeShown(pinLink(s).home)
	switch {
	case s.State == management.LinkWaiting && ours && olderCore:
		return fmt.Errorf("stopped waiting, but the link request to %s still waits, and that home can still approve it: the core here is older than this command and can only withdraw whichever request waits; pluxy link status shows it, and while its match phrase is %s, pluxy unlink withdraws it", home, asked.match)
	case s.State == management.LinkWaiting && ours:
		return unknown
	case s.State == management.LinkWaiting:
		return fmt.Errorf("stopped waiting: this command's link request had ended already, and a later one, to %s, was left waiting", home)
	case s.State == management.LinkLinked && ours:
		return fmt.Errorf("stopped waiting, but %s had approved the request already: this pluxy is linked, and pluxy unlink ends that", home)
	case s.State == management.LinkLinked:
		return fmt.Errorf("stopped waiting: this command's link request had ended already, and the later link to %s was left as it is", home)
	}
	return errors.New("stopped waiting: the link request had ended already")
}
