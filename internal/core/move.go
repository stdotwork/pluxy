package core

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/proxyurl"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
)

func newMoveID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type movePendingError struct{ cause error }

func (e *movePendingError) Error() string {
	return "the move is pending: " + e.cause.Error() + "; it finishes when your home confirms it, and this pluxy does not refresh the account until then"
}

func (e *movePendingError) Unwrap() error { return e.cause }

type moveRefusedError struct{ cause error }

func (e *moveRefusedError) Error() string {
	why := e.cause.Error()
	var he *link.HomeError
	if errors.As(e.cause, &he) && he.Status == http.StatusNotFound {
		why += " (a home whose pluxy is older than moving sign-ins answers this way: update pluxy on your home)"
	}
	if link.NotSent(e.cause) {
		return "your home was not reached and nothing was sent: " + why + "; the account stays on this pluxy, which refreshes it again"
	}
	return "your home did not take the account: " + why + "; it stays on this pluxy, which refreshes it again"
}

func (e *moveRefusedError) Unwrap() error { return e.cause }

func (c *Core) moveAccountToHome(ctx context.Context, id string, start func(id, home, move string) (cred.Record, error)) (management.MoveToHomeReply, error) {
	s := c.node.Status()
	if s.State != management.LinkLinked || s.Home == nil {
		return management.MoveToHomeReply{}, link.ErrNotLinked
	}
	if rec, ok := c.creds.Record(id); ok && rec.Home == s.Home.CoreID {
		return management.MoveToHomeReply{Account: cmp.Or(rec.HomeID, id), AccountHere: rec.ID, Home: *s.Home}, nil
	}
	if s.Connection != management.ConnectionOnline {
		return management.MoveToHomeReply{}, fmt.Errorf("%w: your home is not online, so nothing was moved", link.ErrUnreachable)
	}
	if err := c.node.CanMove(ctx); err != nil {
		return management.MoveToHomeReply{}, err
	}
	if rec, ok := c.creds.Record(id); ok && rec.Home == "" {
		if err := deviceLocal(rec, s.Home.Address); err != nil {
			return management.MoveToHomeReply{}, err
		}
		if err := c.homeKeepsRule(rec); err != nil {
			return management.MoveToHomeReply{}, err
		}
	}
	move := newMoveID()
	if _, err := start(id, s.Home.CoreID, move); err != nil {
		return management.MoveToHomeReply{}, err
	}
	return c.sendMove(ctx, id, move, *s.Home, link.MoveRefused)
}

type hereKind int

const (
	elsewhere hereKind = iota
	hereLoopback
	hereReachable
)

func addressHere(raw string) (string, hereKind) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return "", elsewhere
	}
	if !strings.Contains(raw, "://") {
		raw = "//" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", elsewhere
	}
	host := u.Hostname()
	if thismachine.IsLoopback(host) {
		return host, hereLoopback
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.IsUnspecified() {
		return host, hereLoopback
	}
	if thismachine.Has(host) || ownName(host) {
		return host, hereReachable
	}
	return host, elsewhere
}

func ownName(host string) bool {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return false
	}
	host = strings.TrimSuffix(host, ".")
	short, _, _ := strings.Cut(name, ".")
	for _, n := range []string{name, short} {
		if strings.EqualFold(host, n) || strings.EqualFold(host, n+".local") {
			return true
		}
	}
	return false
}

func deviceLocal(r cred.Record, homeAddress string) error {
	if _, kind := addressHere(homeAddress); kind != elsewhere {
		return nil
	}
	why := func(what, host string, kind hereKind, clear string) error {
		if kind == hereLoopback {
			return fmt.Errorf("%w: account %q's %s names this computer as %s, which on your home and its other devices means their own computer, not this one: change it to an address they can reach, or clear it%s, then move it again",
				cred.ErrConflict, r.ID, what, host, clear)
		}
		return fmt.Errorf("%w: account %q's %s names this computer (%s), so your home and its other devices could use the account only while this computer is on: change it to an address of a computer that stays reachable, or clear it%s, then move it again",
			cred.ErrConflict, r.ID, what, host, clear)
	}
	if host, kind := addressHere(r.Account.ProxyURL); kind != elsewhere {
		return why("proxy_url "+proxyurl.Redact(r.Account.ProxyURL), host, kind, fmt.Sprintf(" (pluxy account set %s proxy_url=)", r.ID))
	}
	var settings map[string]json.RawMessage
	_ = json.Unmarshal(r.Account.Settings, &settings)
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		host, kind := "", elsewhere
		anyString(settings[name], func(v string) bool {
			host, kind = addressHere(v)
			return kind != elsewhere
		})
		if kind != elsewhere {
			return why("setting "+name, host, kind, "")
		}
	}
	return nil
}

func (c *Core) homeKeepsRule(r cred.Record) error {
	names := slices.Concat(r.Account.OnlyFor, r.Account.NotFor)
	if len(names) == 0 {
		return nil
	}
	clearing := fmt.Sprintf("pluxy account set %s only_for=null not_for=null", r.ID)
	if !c.node.HomeKeepsLimits() {
		return fmt.Errorf("%w: account %q is kept for some tools or keys, which your home's pluxy is too old to follow: update pluxy on your home, or let every tool use the account (%s), then move it again", cred.ErrConflict, r.ID, clearing)
	}
	home := c.homeKeys().Client
	for _, name := range names {
		if !connectable(name) && !slices.ContainsFunc(home, func(k link.HomeKey) bool { return k.ID == name }) {
			return fmt.Errorf("%w: account %q names the key %s of this computer in who may use it, which your home does not have: name tools instead, or let every tool use the account (%s), then move it again", cred.ErrConflict, r.ID, name, clearing)
		}
	}
	return nil
}

func anyString(raw json.RawMessage, match func(string) bool) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	var walk func(any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case string:
			return match(x)
		case []any:
			return slices.ContainsFunc(x, walk)
		case map[string]any:
			for _, e := range x {
				if walk(e) {
					return true
				}
			}
		}
		return false
	}
	return walk(v)
}

func (c *Core) sendMove(ctx context.Context, id, move string, home management.LinkHome, refused func(error) bool) (management.MoveToHomeReply, error) {
	rec, err := c.creds.InMove(id, home.CoreID, move)
	if err != nil {
		return management.MoveToHomeReply{}, fmt.Errorf("%w; nothing was sent to your home", err)
	}
	acct := rec.Account
	acct.ID, acct.Credential = rec.ID, nil
	raw, err := json.Marshal(lentAccount{Origin: rec.SignInOrigin(), Rotations: rec.Rotations, ID: rec.ID, Extension: rec.Extension, Label: rec.Label, Named: rec.Named,
		ProviderLabel: rec.ProviderLabel, Identity: rec.Identity, Account: acct, Credential: rec.Credential, IssuedAgo: issuedAgo(rec, time.Now()), FromFile: rec.FromFile})
	if err != nil {
		c.abortMove(id, move, rec.Name())
		return management.MoveToHomeReply{}, err
	}
	name := route.LogName(rec.ID, rec.Name())
	homeID, err := c.node.MoveAccount(ctx, home.CoreID, move, raw)
	switch {
	case err != nil && refused(err):
		c.abortMove(id, move, rec.Name())
		return management.MoveToHomeReply{}, &moveRefusedError{cause: err}
	case err != nil:
		return management.MoveToHomeReply{}, &movePendingError{cause: err}
	}
	c.homeBound.tookIt(rec, home.CoreID)
	lease, _ := c.lender.lease(ctx, rec)
	here, err := c.creds.HandOver(id, move, homeID, lease)
	switch {
	case errors.Is(err, cred.ErrNotFound):
		c.node.LeasesAgain()
		return management.MoveToHomeReply{}, fmt.Errorf("%w: it was removed here while it moved; your home %s has it as %s and lends it back", err, home.Name, homeID)
	case errors.Is(err, cred.ErrMoveEnded):
		log.Printf("link: account %s: your home took it as %s, but its move was cancelled here meanwhile; this pluxy keeps its own copy", name, homeID)
		return management.MoveToHomeReply{}, fmt.Errorf("%w: your home %s took account %q as %s, but %w meanwhile, by a new sign-in or credential, or this pluxy linking to another home or becoming one: this pluxy keeps its own copy and refreshes it, and your home keeps the copy it took, so both now hold the account: remove it on your home, or remove it here and use your home's",
			cred.ErrConflict, home.Name, id, homeID, cred.ErrMoveEnded)
	case err != nil:
		log.Printf("error: link: account %s: your home took it as %s, but this pluxy could not remove its own copy: %v", name, homeID, err)
		return management.MoveToHomeReply{}, fmt.Errorf("your home %s has the account as %s, but this pluxy could not remove its own copy (%w); that copy stays paused and is removed the next time this pluxy connects to your home", home.Name, homeID, err)
	}
	c.node.LeasesAgain()
	c.home.HandedOver(rec.SignInOrigin())
	time.AfterFunc(cred.HandoverWait, c.node.LeasesAgain)
	log.Printf("link: account %s moved to home %s as %s", name, home.Name, homeID)
	return management.MoveToHomeReply{Account: homeID, AccountHere: here, Home: home}, nil
}

func (c *Core) abortMove(id, move, name string) {
	if err := c.creds.AbortMove(id, move); err != nil {
		log.Printf("error: link: account %s: could not resume its refresh after your home did not take the move: %v", route.LogName(id, name), err)
	}
}

func (c *Core) homeAcceptsMove(device, move string, raw json.RawMessage) (string, error) {
	if id, ok, err := c.creds.MovedHere(device, move); err != nil || ok {
		return id, err
	}
	if limit, linked := c.home.LimitOf(device); linked && limit != nil {
		return "", &link.Refusal{Status: http.StatusConflict, Code: "conflict", Message: "it gives this computer only chosen accounts, and takes none from it: to use the account on your other computers, sign in on your home, or let this computer have every account there"}
	}
	var a lentAccount
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", &link.Refusal{Status: http.StatusBadRequest, Code: "invalid_request", Message: "the account cannot be read: " + cleanText(err.Error())}
	}
	rec, err := moveRecord(a)
	if err != nil {
		return "", &link.Refusal{Status: http.StatusBadRequest, Code: "invalid_request", Message: cleanText(err.Error())}
	}
	id, err := c.creds.AcceptMove(device, move, rec)
	switch {
	case errors.Is(err, cred.ErrConflict):
		return "", &link.Refusal{Status: http.StatusConflict, Code: "conflict", Message: cleanText(err.Error())}
	case errors.Is(err, cred.ErrMoveLater):
		return "", &link.Refusal{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: cleanText(err.Error())}
	case errors.Is(err, cred.ErrInvalid):
		return "", &link.Refusal{Status: http.StatusBadRequest, Code: "invalid_request", Message: cleanText(err.Error())}
	}
	return id, err
}

func issuedAgo(r cred.Record, now time.Time) *int64 {
	ago := max(0, now.Unix()-r.Issued().Unix())
	return &ago
}

func moveRecord(a lentAccount) (cred.Record, error) {
	a.Account.ID, a.Account.Credential = a.ID, nil
	r := cred.Record{Origin: a.Origin, Rotations: a.Rotations, ID: a.ID, Extension: a.Extension, Label: a.Label, Named: a.Named, ProviderLabel: a.ProviderLabel,
		Identity: a.Identity, Account: a.Account, Credential: a.Credential, FromFile: a.FromFile}
	if a.IssuedAgo != nil {
		r.IssuedAt = time.Unix(time.Now().Unix()-max(0, *a.IssuedAgo), 0)
	}
	if err := checkSignIn(r); err != nil {
		return cred.Record{}, err
	}
	return r, nil
}

func checkSignIn(r cred.Record) error {
	if r.Origin != "" && !link.ValidCoreID(r.Origin) {
		return fmt.Errorf("invalid sign-in origin")
	}
	if !cred.ValidID(r.ID) {
		return fmt.Errorf("its ID %q is not a valid account ID", r.ID)
	}
	if !host.ValidID(r.Extension) {
		return fmt.Errorf("account %s names no valid extension", r.ID)
	}
	for _, label := range []string{r.Label, r.ProviderLabel} {
		if err := server.CheckSignInLabel(label); err != nil {
			return fmt.Errorf("account %s: %w", r.ID, err)
		}
	}
	if err := checkIdentity(r.Identity); err != nil {
		return fmt.Errorf("account %s: %w", r.ID, err)
	}
	c := r.Credential
	if c.Kind == "" || (c.APIKey == "" && c.AccessToken == "" && c.RefreshToken == "") {
		return fmt.Errorf("account %s holds no sign-in", r.ID)
	}
	a := r.Account
	a.ID, a.Credential = r.ID, nil
	if err := a.Check(); err != nil {
		return fmt.Errorf("account %s: %w", r.ID, err)
	}
	return nil
}

type backupRecordError struct {
	error
	index int
}

func (e *backupRecordError) Unwrap() error { return e.error }

func backupRecord(n int, raw json.RawMessage) (cred.Record, error) {
	var r cred.Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return cred.Record{}, fmt.Errorf("%w: backup account %d cannot be read: %v", cred.ErrInvalid, n, err)
	}
	if r.Format != cred.RecordFormat || r.Home != "" {
		return cred.Record{}, fmt.Errorf("%w: backup account %s is not one of your home's own sign-ins", cred.ErrInvalid, r.ID)
	}
	if err := checkSignIn(r); err != nil {
		return cred.Record{}, fmt.Errorf("%w: backup account %d: %v", cred.ErrInvalid, n, err)
	}
	r.Origin, r.Restored = r.SignInOrigin(), true
	r.Renewing, r.Moving = nil, nil
	return r, nil
}

func (c *Core) takeOver(ctx context.Context, raws []json.RawMessage) (management.TakeOverReply, error) {
	var reply management.TakeOverReply
	if err := c.home.LinkBlocker(); err != nil {
		return reply, fmt.Errorf("%w: %v", cred.ErrConflict, err)
	}
	recs := make([]cred.Record, 0, len(raws))
	for i, raw := range raws {
		r, err := backupRecord(i+1, raw)
		if err != nil {
			return reply, &backupRecordError{err, i}
		}
		recs = append(recs, r)
	}
	unlink := c.node.Busy()
	plan, err := c.creds.PlanTakeOver(recs, unlink)
	if err != nil {
		return reply, err
	}
	if unlink {
		told, err := c.node.Replace(ctx)
		if err != nil {
			return reply, err
		}
		reply.Unlinked, reply.HomeTold = true, told
	}
	if !reply.HomeTold {
		c.home.CheckRestore(plan.Restoring()...)
	}
	ids, err := c.creds.TakeOver(plan)
	if err != nil {
		if reply.Unlinked {
			return reply, fmt.Errorf("this pluxy has already unlinked from its old home, but taking the backup's sign-ins failed, and those it had added were removed again: %w", err)
		}
		return reply, err
	}
	reply.Accounts = ids
	reply.RenewalPause = c.renewalPause()
	cancelled, err := c.creds.AbortMoves("", "this pluxy is a home now")
	if err != nil {
		log.Printf("error: link: after the take-over, some pending moves could not be cancelled: %v", err)
	}
	reply.MovesCancelled = cancelled
	log.Printf("link: this pluxy is now a home, with %d sign-ins taken from its backup", len(ids))
	return reply, nil
}

func (c *Core) renewableSignIns() []string {
	var ids []string
	for _, r := range c.creds.Records() {
		if r.Home == "" && r.Credential.RefreshToken != "" {
			ids = append(ids, r.SignInOrigin())
		}
	}
	return ids
}

func (c *Core) renewalPause() string {
	for _, id := range c.renewableSignIns() {
		if why := c.home.RenewalPause(id); why != "" {
			return why
		}
	}
	return ""
}

func (c *Core) moveHome(ctx context.Context, req management.MoveHomeRequest) (management.MoveHomeReply, error) {
	reply := management.MoveHomeReply{SignIns: []string{}, Unlinked: []string{}}
	home, safe, err := c.node.LookAtCode(ctx, req.Join)
	if err != nil {
		return reply, err
	}
	reply.Home, reply.SignInsTravel = home, safe
	if req.Check {
		return reply, nil
	}
	s, err := c.node.JoinAsOldHome(ctx, req.Join)
	if err != nil {
		return reply, err
	}
	if s.Home != nil {
		reply.Home = *s.Home
	}
	reply.Moved = true
	if err := c.home.MovingTo(reply.Home, c.renewableSignIns()); err != nil {
		return reply, fmt.Errorf("linked to %s, but could not keep sign-in renewals paused: %w", reply.Home.Name, err)
	}
	if reply.Unlinked, err = c.home.MovedTo(reply.Home.Name); err != nil {
		return reply, fmt.Errorf("this pluxy is linked to %s now, but could not let go of its own devices: %w; try again with the same join code", reply.Home.Name, err)
	}
	for _, r := range c.creds.Records() {
		if r.Home != "" {
			continue
		}
		if _, err := c.creds.SetOnlyHere(r.ID, false); err != nil {
			log.Printf("error: link: account %s stays here after your home moved: %v", route.LogName(r.ID, r.Name()), err)
			continue
		}
		reply.SignIns = append(reply.SignIns, r.ID)
	}
	c.homeBound.again()
	return reply, nil
}

func (c *Core) handleMoves(m *server.Management) {
	m.Handle("POST /home/keep", func(w http.ResponseWriter, r *http.Request) {
		if c.renewalPause() == "" || c.node.Busy() {
			respond.Error(w, http.StatusConflict, "conflict", "this pluxy has no paused home to keep")
			return
		}
		retry, err := c.node.ConfirmReplacement(r.Context())
		if writeLinkError(w, err, "home") {
			return
		}
		if err := c.home.Keep(); writeLinkError(w, err, "home") {
			return
		}
		if retry {
			c.bgWG.Go(func() { c.node.RetryReplacement(c.bgCtx, c.home) })
		}
		c.creds.RenewSharedNow()
		respond.JSON(w, http.StatusOK, struct{}{})
	})
	m.Handle("POST /home/move", func(w http.ResponseWriter, r *http.Request) {
		var req management.MoveHomeRequest
		if !respond.ReadJSON(w, r, &req) {
			return
		}
		reply, err := c.moveHome(r.Context(), req)
		if writeLinkError(w, err, "home") {
			return
		}
		respond.JSON(w, http.StatusOK, reply)
	})
	m.Handle("POST /accounts/{id}/move-to-home", func(w http.ResponseWriter, r *http.Request) {
		reply, err := c.homeBound.moveNow(r.Context(), r.PathValue("id"))
		if writeMoveError(w, err) {
			return
		}
		respond.JSON(w, http.StatusOK, reply)
	})
	m.Handle("POST /home/take-over", func(w http.ResponseWriter, r *http.Request) {
		var req management.TakeOverRequest
		if !respond.ReadJSON(w, r, &req) {
			return
		}
		if len(req.Accounts) == 0 {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "the backup holds no sign-in to take")
			return
		}
		reply, err := c.takeOver(r.Context(), req.Accounts)
		if writeMoveError(w, err) {
			return
		}
		respond.JSON(w, http.StatusOK, reply)
	})
}

func writeMoveError(w http.ResponseWriter, err error) bool {
	var nf *cred.NotFoundError
	var bad *backupRecordError
	switch {
	case err == nil:
		return false
	case errors.As(err, &bad):
		respond.JSON(w, http.StatusBadRequest, map[string]any{
			"error":        management.ErrorDetail{Code: "invalid_request", Message: err.Error()},
			"backup_index": bad.index,
		})
	case errors.As(err, &nf):
		respond.Error(w, http.StatusNotFound, "not_found", err.Error())
	case errors.As(err, new(*moveRefusedError)):
		var he *link.HomeError
		switch {
		case errors.Is(err, link.ErrNotLinked), errors.As(err, &he) && he.Code == "conflict":
			respond.Error(w, http.StatusConflict, "conflict", err.Error())
		case errors.Is(err, link.ErrMoveUnsafe), errors.As(err, &he) && he.Code == "invalid_request":
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		case errors.Is(err, link.ErrUnreachable):
			respond.Error(w, http.StatusBadGateway, "home_unreachable", err.Error())
		default:
			respond.Error(w, http.StatusBadGateway, "home_refused", err.Error())
		}
	case errors.As(err, new(*movePendingError)):
		respond.Error(w, http.StatusBadGateway, "move_pending", err.Error())
	case errors.Is(err, link.ErrMoveUnsafe):
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, link.ErrNotLinked):
		respond.Error(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, cred.ErrConflict), errors.Is(err, cred.ErrExists):
		respond.Error(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, cred.ErrInvalid):
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		return writeLinkError(w, err, "account")
	}
	return true
}
