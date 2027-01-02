package core

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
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

func machineName(goos, hostname string) string {
	name := hostname
	if goos == "darwin" {
		name = strings.TrimSuffix(name, ".local")
	}
	if strings.TrimSpace(name) == "" {
		return "pluxy"
	}
	return name
}

func (c *Core) openLink() {
	version, _, _ := buildinfo.Get()
	host, _ := os.Hostname()
	self := link.Self{CoreID: c.coreID, Name: machineName(runtime.GOOS, host), Version: version, OS: runtime.GOOS}
	dir := StateDir(c.opts.ConfigPath)
	c.home = link.NewHome(filepath.Join(dir, devicesFile), self)
	c.node = link.NewNode(filepath.Join(dir, homeLinkFile), filepath.Join(dir, linkEndedFile), self, checkHomeOwned)
	c.takeHomeSettings(c.node.HomeSettings())
}

func (c *Core) startLink() {
	c.home.SetIsNode(c.node.HomeBlocker)
	c.node.SetIsHome(c.home.LinkBlocker)
	c.node.SetEncrypts(c.network.Encrypts)
	c.home.OnLinkedChange(func(linked bool) {
		c.creds.SetSharing(linked)
		c.lender.poke()
	})
	c.node.OnHomeChange(func(home, leaseLink string) {
		c.setLeaseHome(home, leaseLink)
		if home != "" {
			c.linkEndsFirstRun()
		}
	})
	c.node.OnLeases(c.borrow)
	c.creds.OnLeaseRefused(c.node.Ask)
	c.creds.OnLeaseRanOut(c.node.Nudge)
	c.creds.OnLeaseAwaited(c.node.HomeMayAnswer)
	c.node.OnOnline(func() {
		c.creds.AskAgain()
		c.homeBound.again()
		c.lentProviders.online()
	})
	c.node.OnUpdate(c.updateFromHome)
	c.reportUpdate()
	c.node.OnInstall(func() {
		log.Printf("link: your home asks this device to install the providers it lacks now")
		_ = c.lentProviders.installNow(nil, false)
	})
	c.home.OnMove(c.homeAcceptsMove)
	c.home.OnLimited(c.settingsForAccounts)
	c.home.OnOnline(func() {
		c.pokeAddresses()
		c.creds.RenewSharedNow()
	})
	c.useHomeKeys(c.node.HomeKeys())
	c.node.OnKeys(c.useHomeKeys)
	c.node.OnSettings(c.homeSettingsChanged)
	c.node.CheckRestoredRouting(c.matchesRestoredRouting)
	c.home.OnAsk(c.lender.ask)
	c.home.OnUsage(c.takeDeviceUsage)
	c.home.OnSpend(c.holdSpend)
	c.home.OnRunning(c.deviceRunning)
	c.home.OnComputersAsk(c.computersForDevices)
	c.usage.OnAdd(func(e usage.Event) { c.noteSpending(e); c.shareUsage(e) })
	c.home.OnChange(func() { c.publishLinkChange(management.EventDevicesChanged) })
	c.home.OnAsked(func(r management.LinkRequest) { c.publishLinkEvent(management.EventDeviceAsked, r) })
	c.node.OnChange(func() { c.publishLinkChange(management.EventLinkChanged) })
	if _, linked := c.linkedHome(); linked {
		c.linkEndsFirstRun()
	}
	c.node.Start()
	c.bgWG.Go(func() { c.node.RetryReplacement(c.bgCtx, c.home) })
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		c.homeBound.run(c.bgCtx)
	}()
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		c.lender.run(c.bgCtx)
	}()
	c.bgWG.Go(func() {
		watchClock(c.bgCtx, func() {
			c.home.RecheckDevices()
			c.node.Woke()
			c.creds.RenewSharedNow()
			c.accountsChanged()
		})
	})
	c.reloadWG.Go(func() { c.lentProviders.run(c.bgCtx) })
	c.reloadWG.Go(func() { c.applyHomeSettings(c.bgCtx) })
	c.followRunning()
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		c.tellDevicesAddresses(c.bgCtx)
	}()
}

func (c *Core) publishLinkChange(typ string) { c.publishLinkEvent(typ, struct{}{}) }

func (c *Core) publishLinkEvent(typ string, data any) {
	if c.events == nil || !c.events.Listening() {
		return
	}
	if err := c.events.Publish(typ, data); err != nil {
		log.Printf("events: %v", err)
	}
}

func (c *Core) linkEndsFirstRun() {
	if !c.setup.isFirstRun() {
		return
	}
	if err := c.setup.markDone(); err != nil {
		log.Printf("error: setup: recording that a linked pluxy is set up: %v", err)
	}
}

func (c *Core) setLeaseHome(home, leaseLink string) {
	if err := c.creds.SetLeaseLink(home, leaseLink); err != nil {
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

func (c *Core) handleLink(m *server.Management) {
	c.handleMoves(m)
	m.Handle("GET /devices", func(w http.ResponseWriter, r *http.Request) {
		l, err := c.home.List()
		if writeLinkError(w, err, "device") {
			return
		}
		l.Accounts = c.lender.accounts()
		l.HomeAddresses = c.homeAddresses(r.Context())
		c.fillDeviceRequests(l.Devices)
		l.SignInsFolder = c.Config().CredentialsDir
		l.RenewalPause = c.renewalPause()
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
			respond.JSON(w, http.StatusOK, management.LinkingReply{Linking: l, HomeAddresses: c.homeAddresses(r.Context())})
		}
	})
	m.Handle("DELETE /devices/linking", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.home.Close())
	})
	m.Handle("POST /devices/codes", func(w http.ResponseWriter, r *http.Request) {
		var req management.MakeJoinCodeRequest
		if r.ContentLength != 0 && !respond.ReadJSON(w, r, &req) {
			return
		}
		if writeLinkError(w, c.home.NodeBlocker(), "") {
			return
		}
		accounts, err := c.ownAccounts(req.LimitedTo)
		if err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		addresses, err := c.codeAddresses(r.Context(), req.Address)
		var made management.JoinCodeReply
		if err == nil {
			made, err = c.home.NewCode(req.Computers, time.Duration(req.Seconds)*time.Second, addresses, accounts)
		}
		if writeLinkError(w, err, "") {
			return
		}
		respond.JSON(w, http.StatusOK, made)
	})
	m.Handle("DELETE /devices/codes/{id}", func(w http.ResponseWriter, r *http.Request) {
		if writeLinkError(w, c.home.RevokeCode(r.PathValue("id")), "join code") {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	m.Handle("POST /devices/requests/{id}/approve", c.approveDevice)
	m.Handle("POST /devices/requests/{id}/decline", func(w http.ResponseWriter, r *http.Request) {
		if writeLinkError(w, c.home.Decline(r.PathValue("id")), "link request") {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	m.Handle("DELETE /devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		d, err := c.home.Expel(r.PathValue("id"))
		if writeLinkError(w, err, "device") {
			return
		}
		respond.JSON(w, http.StatusOK, d)
	})
	m.Handle("PUT /devices/group", c.setDeviceGroup)
	m.Handle("PATCH /devices/{id}", c.changeDevice)
	m.Handle("POST /devices/{id}/update", func(w http.ResponseWriter, r *http.Request) {
		if writeLinkError(w, c.home.AskToUpdate(r.Context(), r.PathValue("id")), "device") {
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	m.Handle("PUT /link/updates", func(w http.ResponseWriter, r *http.Request) {
		var req management.UpdatePermission
		if !respond.ReadJSON(w, r, &req) || writeLinkError(w, c.node.AllowUpdates(req), "") {
			return
		}
		respond.JSON(w, http.StatusOK, c.linkStatus(c.node.Status()))
	})
	m.Handle("POST /devices/{id}/providers", func(w http.ResponseWriter, r *http.Request) {
		d, err := c.home.AskToInstall(r.Context(), r.PathValue("id"))
		if writeLinkError(w, err, "device") {
			return
		}
		respond.JSON(w, http.StatusAccepted, management.DeviceReply{Device: d})
	})
	m.Handle("GET /devices/traffic", func(w http.ResponseWriter, _ *http.Request) { respond.JSON(w, http.StatusOK, c.computersTraffic()) })
	m.Handle("GET /link/computers", func(w http.ResponseWriter, r *http.Request) {
		computers, err := c.node.Computers(r.Context())
		if writeLinkError(w, err, "") {
			return
		}
		respond.JSON(w, http.StatusOK, computers)
	})
	m.Handle("GET /link", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.linkStatus(c.node.Status()))
	})
	m.Handle("POST /link/reconnect/{revision}", func(w http.ResponseWriter, r *http.Request) {
		if !c.node.Reconnect(r.PathValue("revision")) {
			respond.Error(w, http.StatusConflict, "conflict", "the connection to your home changed. Check its status before trying again")
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	m.Handle("POST /link/providers", func(w http.ResponseWriter, r *http.Request) {
		var req management.InstallProvidersRequest
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		if _, linked := c.linkedHome(); !linked {
			writeLinkError(w, link.ErrNotLinked, "")
			return
		}
		if err := c.lentProviders.installNow(req.Allow, true); err != nil {
			respond.Error(w, http.StatusConflict, "conflict", err.Error())
			return
		}
		respond.JSON(w, http.StatusAccepted, c.linkStatus(c.node.Status()))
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
		s = c.linkStatus(s)
		code := http.StatusAccepted
		if s.State == management.LinkLinked {
			code = http.StatusOK
		}
		respond.JSON(w, code, s)
	})
	m.Handle("DELETE /link/requests/{match}", func(w http.ResponseWriter, r *http.Request) {
		s, err := c.node.Withdraw(r.Context(), r.PathValue("match"))
		if writeLinkError(w, err, "link request") {
			return
		}
		respond.JSON(w, http.StatusOK, s)
	})
	m.Handle("POST /link/switch/{revision}", func(w http.ResponseWriter, r *http.Request) {
		var req management.LinkToHomeRequest
		if !respond.ReadJSON(w, r, &req) {
			return
		}
		s, err := c.node.Switch(r.Context(), r.PathValue("revision"), req.Address, req.Name)
		if writeLinkError(w, err, "home") {
			return
		}
		respond.JSON(w, http.StatusOK, c.linkStatus(s))
	})
	m.Handle("DELETE /link/switch/{revision}", func(w http.ResponseWriter, r *http.Request) {
		s, err := c.node.UnlinkForSwitch(r.Context(), r.PathValue("revision"))
		if writeLinkError(w, err, "home") {
			return
		}
		respond.JSON(w, http.StatusOK, s)
	})
	m.Handle("DELETE /link", func(w http.ResponseWriter, r *http.Request) {
		s, err := c.node.Unlink(r.Context())
		if writeLinkError(w, err, "home") {
			return
		}
		respond.JSON(w, http.StatusOK, s)
	})
}

func (c *Core) linkStatus(s management.LinkStatus) management.LinkStatus {
	c.homeBound.addAccounts(&s)
	if s.State == management.LinkLinked {
		s.ReconnectRevision = s.SwitchRevision
		s.SwitchWithCode = s.SwitchRevision != ""
	}
	return s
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
	case errors.Is(err, link.ErrGroupKeys), errors.Is(err, link.ErrGroup), errors.Is(err, link.ErrNoName):
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, link.ErrLinked):
		respond.JSON(w, http.StatusConflict, map[string]any{
			"error":  management.ErrorDetail{Code: "conflict", Message: err.Error()},
			"reason": "already_linked",
		})
	case errors.Is(err, link.ErrAccessChanged), errors.Is(err, link.ErrLinkChanged), errors.Is(err, link.ErrGroupChanged), errors.Is(err, link.ErrNameTaken), errors.Is(err, link.ErrNotPending), errors.Is(err, link.ErrIsHome), errors.Is(err, link.ErrIsNode),
		errors.Is(err, link.ErrWaiting), errors.Is(err, link.ErrAsking), errors.Is(err, link.ErrNotLinked), errors.Is(err, link.ErrDeviceAway), errors.Is(err, link.ErrDeviceOld), errors.Is(err, link.ErrUpdateUnavailable), errors.Is(err, link.ErrTooManyCodes):
		respond.Error(w, http.StatusConflict, "conflict", err.Error())
	case errors.As(err, &he):
		switch he.Code {
		case "invalid_request":
			respond.Error(w, http.StatusBadRequest, "invalid_request", he.Message)
		case "link_closed":
			respond.Error(w, http.StatusConflict, "link_closed", he.Message)
		case "code_ended":
			respond.Error(w, http.StatusConflict, "code_ended", he.Message)
		case "not_reachable":
			respond.Error(w, http.StatusConflict, "not_reachable", he.Message)
		case "conflict":
			respond.Error(w, http.StatusConflict, "conflict", he.Message)
		default:
			respond.Error(w, http.StatusBadGateway, "home_refused", he.Message)
		}
	case errors.Is(err, link.ErrUnreachable):
		respond.Error(w, http.StatusBadGateway, link.CodeUnreached(err), err.Error())
	default:
		respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
	}
	return true
}
