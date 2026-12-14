package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/link"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

func newMoveID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (c *Core) moveAccountToHome(ctx context.Context, id string) (management.MoveToHomeReply, error) {
	s := c.node.Status()
	if s.State != management.LinkLinked || s.Home == nil {
		return management.MoveToHomeReply{}, link.ErrNotLinked
	}
	if s.Connection != management.ConnectionOnline {
		return management.MoveToHomeReply{}, fmt.Errorf("%w: the home is not online, so nothing was moved", link.ErrUnreachable)
	}
	move := newMoveID()
	if _, err := c.creds.StartMove(id, s.Home.CoreID, move); err != nil {
		return management.MoveToHomeReply{}, err
	}
	return c.sendMove(ctx, id, move, *s.Home)
}

func (c *Core) sendMove(ctx context.Context, id, move string, home management.LinkHome) (management.MoveToHomeReply, error) {
	rec, ok := c.creds.Record(id)
	if !ok {
		return management.MoveToHomeReply{}, cred.ErrNotFound
	}
	acct := rec.Account
	acct.ID, acct.Credential = rec.ID, nil
	raw, err := json.Marshal(lentAccount{ID: rec.ID, Extension: rec.Extension, Label: rec.Label, Named: rec.Named,
		ProviderLabel: rec.ProviderLabel, Identity: rec.Identity, Account: acct, Credential: rec.Credential})
	if err != nil {
		return management.MoveToHomeReply{}, err
	}
	homeID, err := c.node.MoveAccount(ctx, move, raw)
	switch {
	case errors.Is(err, link.ErrUnreachable):
		log.Printf("link: account %s: the home did not answer the move; it stays paused and finishes when the home is back", route.LogName(rec.ID, rec.Name()))
		return management.MoveToHomeReply{}, err
	case err != nil:
		if aerr := c.creds.AbortMove(id, move); aerr != nil {
			log.Printf("error: link: account %s: could not resume its refresh after the home refused the move: %v", route.LogName(rec.ID, rec.Name()), aerr)
		}
		return management.MoveToHomeReply{}, err
	}
	if err := c.creds.FinishMove(id, move); err != nil {
		return management.MoveToHomeReply{}, err
	}
	c.node.LeasesAgain()
	log.Printf("link: account %s moved to home %s as %s", route.LogName(rec.ID, rec.Name()), home.Name, homeID)
	return management.MoveToHomeReply{Account: homeID, Home: home}, nil
}

func (c *Core) resumeMoves() {
	s := c.node.Status()
	if s.State != management.LinkLinked || s.Home == nil {
		return
	}
	for _, r := range c.creds.Moving() {
		if r.Moving.Home != s.Home.CoreID {
			continue
		}
		if _, err := c.sendMove(c.bgCtx, r.ID, r.Moving.Move, *s.Home); err != nil {
			log.Printf("link: account %s: its move to the home is not finished yet: %v", route.LogName(r.ID, r.Name()), err)
		}
	}
}

func (c *Core) homeAcceptsMove(device, move string, raw json.RawMessage) (string, error) {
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
	case errors.Is(err, cred.ErrInvalid):
		return "", &link.Refusal{Status: http.StatusBadRequest, Code: "invalid_request", Message: cleanText(err.Error())}
	}
	return id, err
}

func moveRecord(a lentAccount) (cred.Record, error) {
	if !cred.ValidID(a.ID) {
		return cred.Record{}, fmt.Errorf("its ID %q is not a valid account ID", a.ID)
	}
	if !host.ValidID(a.Extension) {
		return cred.Record{}, fmt.Errorf("account %s names no valid extension", a.ID)
	}
	for _, label := range []string{a.Label, a.ProviderLabel} {
		if _, err := server.CheckLabel(label); err != nil {
			return cred.Record{}, fmt.Errorf("account %s: %w", a.ID, err)
		}
	}
	if err := checkIdentity(a.Identity); err != nil {
		return cred.Record{}, fmt.Errorf("account %s: %w", a.ID, err)
	}
	c := a.Credential
	if c.Kind == "" || (c.APIKey == "" && c.AccessToken == "" && c.RefreshToken == "") {
		return cred.Record{}, fmt.Errorf("account %s holds no sign-in to move", a.ID)
	}
	a.Account.ID, a.Account.Credential = a.ID, nil
	return cred.Record{ID: a.ID, Extension: a.Extension, Label: a.Label, Named: a.Named, ProviderLabel: a.ProviderLabel,
		Identity: a.Identity, Account: a.Account, Credential: c}, nil
}

func (c *Core) takeOver(ctx context.Context, raws []json.RawMessage) (management.TakeOverReply, error) {
	if err := c.home.LinkBlocker(); err != nil {
		return management.TakeOverReply{}, fmt.Errorf("%w: %v", cred.ErrConflict, err)
	}
	recs := make([]cred.Record, 0, len(raws))
	for i, raw := range raws {
		var r cred.Record
		if err := json.Unmarshal(raw, &r); err != nil {
			return management.TakeOverReply{}, fmt.Errorf("%w: backup account %d cannot be read: %v", cred.ErrInvalid, i+1, err)
		}
		if r.Format != cred.RecordFormat || r.Home != "" {
			return management.TakeOverReply{}, fmt.Errorf("%w: backup account %s is not one of the home's own sign-ins", cred.ErrInvalid, r.ID)
		}
		r.Renewing, r.Moving = nil, nil
		recs = append(recs, r)
	}
	var reply management.TakeOverReply
	if c.node.Busy() {
		u, err := c.node.Unlink(ctx)
		if err != nil {
			return reply, err
		}
		reply.Unlinked, reply.HomeTold = true, u.HomeTold
	}
	plan := c.creds.Plan()
	for _, r := range recs {
		if _, err := plan.Create(r); err != nil {
			return reply, err
		}
	}
	var made []string
	for _, r := range recs {
		next, err := c.creds.Create(r)
		if err != nil {
			for _, id := range made {
				_ = c.creds.Remove(id)
			}
			return reply, err
		}
		made = append(made, next.ID)
	}
	reply.Accounts = made
	if reply.Accounts == nil {
		reply.Accounts = []string{}
	}
	log.Printf("link: this pluxy is now a home, with %d sign-ins taken from its backup", len(made))
	return reply, nil
}

func (c *Core) handleMoves(m *server.Management) {
	m.Handle("POST /accounts/{id}/move-to-home", func(w http.ResponseWriter, r *http.Request) {
		reply, err := c.moveAccountToHome(r.Context(), r.PathValue("id"))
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
	switch {
	case err == nil:
		return false
	case errors.As(err, &nf):
		respond.Error(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, link.ErrNotLinked):
		respond.Error(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, cred.ErrConflict):
		respond.Error(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, cred.ErrInvalid):
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		return writeLinkError(w, err, "account")
	}
	return true
}
