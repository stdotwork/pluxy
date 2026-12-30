package link

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
)

const replacedPath = Prefix + "replacement"
const homeAbsent = 15 * time.Minute

type replacement struct {
	Claim   string   `json:"claim,omitempty"`
	Older   bool     `json:"older,omitempty"`
	By      string   `json:"by"`
	Name    string   `json:"name"`
	SignIns []string `json:"sign_ins,omitempty"`
}

type ownership struct {
	renewals  sync.RWMutex
	file      jsonFile[replacement]
	replaced  replacement
	unseen    map[string]bool
	confirmed map[string]bool
	restored  map[string]bool
}

func (h *Home) checkOwnership(path string) {
	h.owner.file.path = filepath.Join(filepath.Dir(path), "home-replaced.json")
	r, found, err := h.owner.file.load()
	if err != nil || found && !ValidCoreID(r.By) {
		log.Printf("error: link: cannot read %s, so sign-in renewals are paused", h.owner.file.path)
		r = replacement{By: "unknown"}
	}
	h.owner.replaced = r
	h.owner.unseen = make(map[string]bool)
	for _, d := range h.devices.list {
		h.owner.unseen[d.ID] = true
	}
}

func (h *Home) RecheckDevices() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.owner.confirmed = nil
	for _, d := range h.devices.list {
		if h.conns[d.ID] == nil {
			h.owner.unseen[d.ID] = true
		}
	}
	h.changed()
}

func (h *Home) CheckRestore(origins ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if slices.ContainsFunc(h.devices.list, func(d storedDevice) bool { return d.LimitedTo == nil }) {
		return
	}
	if h.owner.restored == nil {
		h.owner.restored = make(map[string]bool)
	}
	for _, id := range origins {
		h.owner.restored[id] = true
	}
}

func (h *Home) RenewalPause(signIn string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.renewalPause(signIn)
}

func (h *Home) renewalPause(signIn string) string {
	r := h.owner.replaced
	if r.By != "" && (len(r.SignIns) == 0 || slices.Contains(r.SignIns, signIn)) {
		if r.Older {
			return "An older pluxy could not confirm which computer is home. Sign-in renewals are paused. Update pluxy on both computers."
		}
		if r.Name != "" {
			return fmt.Sprintf("%s took over as home. Sign-in renewals here are paused.", r.Name)
		}
		return "Another computer may have taken over as home. Sign-in renewals here are paused."
	}
	if h.owner.restored[signIn] {
		return "This computer restored a backup. Sign-in renewals are paused until you confirm which home should use it."
	}
	if h.mayHoldMore() && h.owner.confirmed == nil {
		return "This home cannot check its list of devices. Sign-in renewals are paused."
	}
	now := h.now().Round(0)
	for _, d := range h.devices.list {
		if d.LimitedTo != nil || h.owner.confirmed[d.ID] {
			continue
		}
		seen := d.LastSeen
		if c := h.conns[d.ID]; c != nil {
			t := c.seen()
			seen = &t
		}
		if h.owner.unseen[d.ID] || seen != nil && (now.Sub(*seen) >= homeAbsent || now.Before(seen.Add(-time.Minute))) {
			return fmt.Sprintf("Is this still your home? Sign-in renewals are paused until %s checks in or you confirm.", d.Name)
		}
	}
	return ""
}

func (h *Home) BeginRenewal(signIn string) (func(), string) {
	h.owner.renewals.RLock()
	if reason := h.RenewalPause(signIn); reason != "" {
		h.owner.renewals.RUnlock()
		return nil, reason + " " + management.RenewalChoices
	}
	return h.owner.renewals.RUnlock, ""
}

func (h *Home) Keep() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.owner.file.remove(); err != nil {
		return err
	}
	h.owner.replaced = replacement{}
	clear(h.owner.restored)
	h.owner.confirmed = make(map[string]bool)
	for _, d := range h.devices.list {
		if h.conns[d.ID] == nil {
			h.owner.confirmed[d.ID] = true
		}
	}
	h.changed()
	return nil
}

func (h *Home) pause(r replacement) error {
	if err := h.owner.file.save(r); err != nil {
		return err
	}
	h.owner.replaced = r
	h.changed()
	log.Printf("link: sign-in renewals paused. %s", management.RenewalChoices)
	return nil
}

func (h *Home) MovingTo(home management.LinkHome, signIns []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range signIns {
		if h.renewalPause(id) != "" {
			return h.pause(replacement{By: home.CoreID, Name: home.Name, SignIns: signIns})
		}
	}
	return nil
}

func (h *Home) HandedOver(origin string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.owner.restored, origin)
	r := h.owner.replaced
	if !slices.Contains(r.SignIns, origin) {
		return
	}
	r.SignIns = slices.DeleteFunc(slices.Clone(r.SignIns), func(s string) bool { return s == origin })
	var err error
	if len(r.SignIns) == 0 {
		r = replacement{}
		err = h.owner.file.remove()
	} else {
		err = h.owner.file.save(r)
	}
	if err != nil {
		log.Printf("error: link: recording the handover: %v", err)
		return
	}
	h.owner.replaced = r
}

func (h *Home) olderDeviceLeft(d storedDevice) error {
	h.owner.renewals.Lock()
	defer h.owner.renewals.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	i := h.devices.index(d.ID)
	if i < 0 || h.devices.list[i].TokenSHA256 != d.TokenSHA256 || h.devices.list[i].LimitedTo != nil || h.owner.replaced.By != "" {
		return nil
	}
	return h.pause(replacement{By: d.ID, Older: true})
}

func noticeToken(sum string) string { return hashOf("pluxy home replacement " + sum) }

func (h *Home) serveReplacement(w http.ResponseWriter, r *http.Request, gate Gate) {
	var d storedDevice
	_, ok := gate.CheckToken(w, r, "home replacement notices", func(token string) bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, candidate := range h.devices.list {
			if subtle.ConstantTimeCompare([]byte(noticeToken(candidate.TokenSHA256)), []byte(token)) == 1 {
				d = candidate
				return true
			}
		}
		return false
	})
	if !ok {
		return
	}
	var claim string
	if raw, ok := respond.Body(w, r, maxBody); !ok || !respond.Decode(w, raw, &claim) {
		return
	}
	if !wordy(claim, 64) {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "missing replacement ID")
		return
	}
	h.owner.renewals.Lock()
	defer h.owner.renewals.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	current, ok := h.devices.byTokenHash(d.TokenSHA256)
	switch {
	case !ok || current.LimitedTo != nil:
		respond.Error(w, http.StatusForbidden, "forbidden", "only a computer linked to every account can replace this home")
	case h.owner.replaced.By != "" && (h.owner.replaced.By != d.ID || h.owner.replaced.Claim != claim):
		respond.Error(w, http.StatusConflict, "conflict", "another computer already replaced this home. Use the home that took over first")
	case h.owner.replaced.By == d.ID:
		w.WriteHeader(http.StatusNoContent)
	default:
		if err := h.pause(replacement{By: d.ID, Name: current.Name, Claim: claim}); err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", "the old home could not save that it was replaced")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type replacementNotice struct {
	homeLink
	Claim    string `json:"claim"`
	Selected bool   `json:"selected"`
}

func (n *Node) replacementFile() jsonFile[replacementNotice] {
	return jsonFile[replacementNotice]{path: filepath.Join(filepath.Dir(n.file.Path()), "tell-old-home.json")}
}

func (n *Node) tellOldHome(ctx context.Context, l *replacementNotice) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, unlinkTellWait)
	defer cancel()
	s := n.search(ctx, l.HomeID, n.waysHome(&l.homeLink))
	defer s.stop()
	r := s.next()
	if r == nil {
		return false, nil
	}
	defer r.close()
	err := callWith(ctx, r.client, http.MethodPost, r.address+replacedPath, l.Token, l.Claim, nil)
	var he *HomeError
	if errors.As(err, &he) && (he.Status == http.StatusNotFound || he.Status == http.StatusMethodNotAllowed) {
		return false, &HomeError{Status: he.Status, Code: "conflict", Message: "the old home cannot pause renewals. Update pluxy there or use pluxy home move on that computer"}
	}
	return err == nil, err
}

func (n *Node) Replace(ctx context.Context) (bool, error) {
	n.notices.Lock()
	defer n.notices.Unlock()
	n.mu.Lock()
	l := n.link
	if l == nil {
		n.mu.Unlock()
		return false, ErrNotLinked
	}
	if n.attempt != nil {
		n.mu.Unlock()
		return false, ErrAsking
	}
	n.takingOver = true
	defer func() {
		n.mu.Lock()
		n.takingOver = false
		n.mu.Unlock()
	}()
	notice := replacementNotice{homeLink: homeLink{
		HomeID: l.HomeID, Address: l.Address, Addresses: slices.Clone(l.Addresses), OnHomeNetwork: l.OnHomeNetwork,
		Token: noticeToken(hashOf(l.Token)),
	}}
	n.mu.Unlock()
	f := n.replacementFile()
	saved, found, err := f.load()
	if err != nil {
		return false, err
	}
	if found && saved.Token == notice.Token && saved.HomeID == notice.HomeID {
		notice.Claim = saved.Claim
	} else {
		notice.Claim = randomText(16)
	}
	if err := f.save(notice); err != nil {
		return false, err
	}
	told, err := n.tellOldHome(ctx, &notice)
	if err != nil {
		var he *HomeError
		if errors.As(err, &he) && he.Status >= 400 && he.Status < 500 {
			return false, errors.Join(err, f.remove())
		}
		return false, err
	}
	if err := n.drop(l, management.LinkEnded{Why: management.EndedUnlinked, Message: "this computer took over as home"}); err != nil {
		return false, err
	}
	if told {
		if err := f.remove(); err != nil {
			log.Printf("link: removing the acknowledged replacement notice: %v", err)
		}
	}
	return told, nil
}

func (n *Node) ConfirmReplacement(ctx context.Context) (bool, error) {
	n.notices.Lock()
	defer n.notices.Unlock()
	f := n.replacementFile()
	notice, ok, err := f.load()
	if err != nil || !ok || notice.Selected {
		return false, err
	}
	told, err := n.tellOldHome(ctx, &notice)
	if err != nil {
		return false, err
	}
	if told {
		return false, f.remove()
	}
	notice.Selected = true
	return true, f.save(notice)
}

func (n *Node) RetryReplacement(ctx context.Context, home *Home) {
	for delay := time.Second; ; delay = min(5*time.Minute, delay*2) {
		if err := n.retryReplacement(ctx, home); err == nil {
			return
		} else if ctx.Err() == nil && !errors.Is(err, ErrUnreachable) {
			log.Printf("link: cannot tell the old home that it was replaced: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (n *Node) retryReplacement(ctx context.Context, home *Home) error {
	n.notices.Lock()
	defer n.notices.Unlock()
	f := n.replacementFile()
	notice, ok, err := f.load()
	if err != nil || !ok || !notice.Selected {
		return err
	}
	told, err := n.tellOldHome(ctx, &notice)
	if told {
		return f.remove()
	}
	if err == nil {
		return ErrUnreachable
	}
	var he *HomeError
	if !errors.As(err, &he) {
		return err
	}
	switch he.Status {
	case http.StatusForbidden, http.StatusUnauthorized, http.StatusConflict, http.StatusNotFound, http.StatusMethodNotAllowed:
		home.owner.renewals.Lock()
		defer home.owner.renewals.Unlock()
		home.mu.Lock()
		defer home.mu.Unlock()
		if err := home.pause(replacement{By: notice.HomeID, Older: he.Status == http.StatusNotFound || he.Status == http.StatusMethodNotAllowed}); err != nil {
			return err
		}
		return f.remove()
	}
	return err
}
