package core

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/buildinfo"
	"github.com/stdotwork/pluxy/next/internal/link"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	devicesFile   = "devices.json"
	homeLinkFile  = "home-link.json"
	linkEndedFile = "link-ended.json"
)

func coreIDFrom(publicKey []byte) string {
	m := hmac.New(sha256.New, publicKey)
	m.Write([]byte("pluxy core id"))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

func (c *Core) openLink() {
	version, _, _ := buildinfo.Get()
	name, err := os.Hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		name = "pluxy"
	}
	self := link.Self{CoreID: c.coreID, Name: name, Version: version, OS: runtime.GOOS}
	dir := StateDir(c.opts.ConfigPath)
	c.home = link.NewHome(filepath.Join(dir, devicesFile), self)
	c.node = link.NewNode(filepath.Join(dir, homeLinkFile), filepath.Join(dir, linkEndedFile), self, checkHomeOwned)
	c.takeHomeSettings(c.node.HomeSettings())
}

func (c *Core) startLink() {
	c.home.SetIsNode(c.node.Busy)
	c.node.SetIsHome(c.home.LinkBlocker)
	c.home.OnLinkedChange(func(linked bool) {
		c.creds.SetSharing(linked)
		c.lender.poke()
	})
	c.node.OnHomeChange(c.setLeaseHome)
	c.node.OnLeases(c.borrow)
	c.creds.OnLeaseRefused(c.node.Ask)
	c.node.OnOnline(func() {
		c.creds.AskAgain()
		go c.resumeMoves()
	})
	c.home.OnMove(c.homeAcceptsMove)
	c.useHomeKeys(c.node.HomeKeys())
	c.node.OnKeys(c.useHomeKeys)
	c.node.OnSettings(c.homeSettingsChanged)
	c.home.OnAsk(c.lender.ask)
	c.home.OnUsage(c.takeDeviceUsage)
	c.usage.OnAdd(c.shareUsage)
	c.home.OnChange(func() { c.publishLinkChange(management.EventDevicesChanged) })
	c.node.OnChange(func() { c.publishLinkChange(management.EventLinkChanged) })
	c.node.Start()
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		c.lender.run(c.bgCtx)
	}()
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		c.lentProviders.run(c.bgCtx)
	}()
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		c.applyHomeSettings(c.bgCtx)
	}()
}

func (c *Core) publishLinkChange(typ string) {
	if c.events == nil || !c.events.Listening() {
		return
	}
	if err := c.events.Publish(typ, struct{}{}); err != nil {
		log.Printf("events: %v", err)
	}
}

func (c *Core) setLeaseHome(home string) {
	if err := c.creds.SetLeaseHome(home); err != nil {
		log.Printf("error: link: removing the accounts lent by a home this pluxy is no longer linked to: %v", err)
	}
}

func (c *Core) stopLink() {
	if c.node != nil {
		c.node.Stop()
	}
	if c.home != nil {
		c.home.Stop()
	}
}

func (c *Core) CoreID() string { return c.coreID }

func (c *Core) LinkHandler(m *server.Management) http.Handler { return c.home.Handler(m) }

func (c *Core) ServeDescriptor(w http.ResponseWriter, r *http.Request) { c.home.ServeDescriptor(w, r) }

func (c *Core) homeAddresses() management.HomeAddresses {
	listen := c.ListenAddr()
	if listen == "" {
		listen, _ = c.setupCoreTarget()
	}
	return link.HomeAddresses(listen, c.Config().TLS.Enable, net.InterfaceAddrs, wildcardDualStack())
}

func (c *Core) handleLink(m *server.Management) {
	c.handleMoves(m)
	m.Handle("GET /devices", func(w http.ResponseWriter, r *http.Request) {
		l, err := c.home.List()
		if writeLinkError(w, err, "device") {
			return
		}
		l.Accounts = c.lender.accounts()
		l.HomeAddresses = c.homeAddresses()
		counts := c.deviceRequests(time.Now())
		for i, d := range l.Devices {
			n := counts[d.ID]
			l.Devices[i].Requests = &n
		}
		respond.JSON(w, http.StatusOK, l)
	})
	m.Handle("POST /devices/linking", func(w http.ResponseWriter, r *http.Request) {
		var req management.OpenLinkingRequest
		if r.ContentLength != 0 && !respond.ReadJSON(w, r, &req) {
			return
		}
		if req.Seconds < 0 {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "seconds must be 0 (the default, 10 minutes) or more")
			return
		}
		l, err := c.home.Open(time.Duration(req.Seconds) * time.Second)
		switch {
		case errors.Is(err, link.ErrIsNode), errors.Is(err, link.ErrBroken):
			writeLinkError(w, err, "")
		case err != nil:
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		default:
			respond.JSON(w, http.StatusOK, management.LinkingReply{Linking: l, HomeAddresses: c.homeAddresses()})
		}
	})
	m.Handle("DELETE /devices/linking", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.home.Close())
	})
	m.Handle("POST /devices/requests/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
		d, err := c.home.Approve(r.PathValue("id"))
		if writeLinkError(w, err, "link request") {
			return
		}
		respond.JSON(w, http.StatusOK, management.DeviceReply{Device: d})
	})
	m.Handle("POST /devices/requests/{id}/decline", func(w http.ResponseWriter, r *http.Request) {
		if writeLinkError(w, c.home.Decline(r.PathValue("id")), "link request") {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	m.Handle("DELETE /devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		d, err := c.home.Remove(r.PathValue("id"))
		if writeLinkError(w, err, "device") {
			return
		}
		respond.JSON(w, http.StatusOK, d)
	})
	m.Handle("GET /link", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.node.Status())
	})
	m.Handle("POST /link", func(w http.ResponseWriter, r *http.Request) {
		var req management.LinkToHomeRequest
		if !respond.ReadJSON(w, r, &req) {
			return
		}
		s, err := c.node.Link(r.Context(), req.Address, req.Name)
		if writeLinkError(w, err, "home") {
			return
		}
		respond.JSON(w, http.StatusAccepted, s)
	})
	m.Handle("DELETE /link", func(w http.ResponseWriter, r *http.Request) {
		s, err := c.node.Unlink(r.Context())
		if writeLinkError(w, err, "home") {
			return
		}
		respond.JSON(w, http.StatusOK, s)
	})
}

func writeLinkError(w http.ResponseWriter, err error, what string) bool {
	var he *link.HomeError
	switch {
	case err == nil:
		return false
	case errors.Is(err, link.ErrBroken):
		respond.Error(w, http.StatusServiceUnavailable, "unavailable", err.Error())
	case errors.Is(err, link.ErrNotFound):
		respond.Error(w, http.StatusNotFound, "not_found", "no such "+what)
	case errors.Is(err, link.ErrNotPending), errors.Is(err, link.ErrIsHome), errors.Is(err, link.ErrIsNode),
		errors.Is(err, link.ErrLinked), errors.Is(err, link.ErrWaiting):
		respond.Error(w, http.StatusConflict, "conflict", err.Error())
	case errors.As(err, &he):
		switch he.Code {
		case "invalid_request":
			respond.Error(w, http.StatusBadRequest, "invalid_request", he.Message)
		case "link_closed":
			respond.Error(w, http.StatusConflict, "link_closed", he.Message)
		case "conflict":
			respond.Error(w, http.StatusConflict, "conflict", he.Message)
		default:
			respond.Error(w, http.StatusBadGateway, "home_refused", he.Message)
		}
	case errors.Is(err, link.ErrUnreachable):
		respond.Error(w, http.StatusBadGateway, "home_unreachable", err.Error())
	default:
		respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
	}
	return true
}
