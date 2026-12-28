package core

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
)

type deviceLimit struct {
	LimitedTo json.RawMessage `json:"limited_to"`
}

func (c *Core) approveDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		deviceLimit
		GroupRevision json.RawMessage `json:"group_revision"`
	}
	if !respond.ReadOptional(w, r, &req) {
		return
	}
	var d management.Device
	var err error
	if len(req.GroupRevision) != 0 {
		var revision string
		if len(req.LimitedTo) != 0 || json.Unmarshal(req.GroupRevision, &revision) != nil || revision == "" {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "send a group_revision from /devices without limited_to")
			return
		}
		d, err = c.home.ApproveGroup(r.PathValue("id"), revision)
	} else if len(req.LimitedTo) == 0 {
		d, err = c.home.Approve(r.PathValue("id"))
	} else {
		accounts, bad := c.chosenAccounts(req.LimitedTo)
		if bad != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", bad.Error())
			return
		}
		d, err = c.home.ApproveFor(r.PathValue("id"), accounts)
	}
	if writeLinkError(w, err, "link request") {
		return
	}
	respond.JSON(w, http.StatusOK, management.DeviceReply{Device: d})
}

type deviceChange struct {
	deviceLimit
	Name           *string         `json:"name"`
	AccessRevision json.RawMessage `json:"access_revision"`
}

func (c *Core) changeDevice(w http.ResponseWriter, r *http.Request) {
	var req deviceChange
	if !respond.ReadStrict(w, r, &req) {
		return
	}
	var revision string
	if len(req.AccessRevision) != 0 && (len(req.LimitedTo) == 0 || json.Unmarshal(req.AccessRevision, &revision) != nil || revision == "") {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "send an access_revision from /devices with limited_to")
		return
	}
	if req.Name != nil {
		if len(req.LimitedTo) > 0 {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "change name and limited_to in two requests")
			return
		}
		d, err := c.home.Rename(r.PathValue("id"), *req.Name)
		if writeLinkError(w, err, "device") {
			return
		}
		respond.JSON(w, http.StatusOK, management.DeviceReply{Device: d})
		return
	}
	accounts, err := c.chosenAccounts(req.LimitedTo)
	if err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	d, err := c.home.LimitAt(r.PathValue("id"), accounts, revision)
	if writeLinkError(w, err, "device") {
		return
	}
	respond.JSON(w, http.StatusOK, d)
}

func (c *Core) chosenAccounts(raw json.RawMessage) (*[]string, error) {
	var ids *[]string
	if len(raw) == 0 || json.Unmarshal(raw, &ids) != nil {
		return nil, fmt.Errorf("limited_to must be a list of account IDs, or null for every account")
	}
	return c.ownAccounts(ids)
}

func (c *Core) ownAccounts(ids *[]string) (*[]string, error) {
	if ids == nil {
		return nil, nil
	}
	for _, id := range *ids {
		if rec, ok := c.creds.Record(id); !ok || rec.Home != "" {
			return nil, fmt.Errorf("limited_to names %q, which is not an account of this pluxy", id)
		}
	}
	slices.Sort(*ids)
	chosen := slices.Compact(*ids)
	return &chosen, nil
}

func (c *Core) settingsForAccounts(s link.HomeSettings, accounts []string) link.HomeSettings {
	providers := map[string]bool{}
	for _, id := range accounts {
		if rec, ok := c.creds.Record(id); ok {
			providers[rec.Extension] = true
		}
	}
	out := link.HomeSettings{Config: json.RawMessage(`{"routing":{}}`), Packages: []link.HomePackage{}}
	if o, err := parseHomeOwned(s.Config); err != nil {
		log.Printf("error: link: the settings of a device with chosen accounts cannot be read, so it gets none: %v", err)
	} else if raw, err := json.Marshal(o.only(accounts, providers)); err == nil {
		out.Config = raw
	}
	pkgs := c.cur.Load().pkgs
	for _, p := range s.Packages {
		if d, ok := c.describe(pkgs[p.ID]); providers[p.ID] || ok && !slices.Contains(d.Kinds, packages.KindProvider) {
			out.Packages = append(out.Packages, p)
		}
	}
	return out
}

func (o homeOwned) only(accounts []string, providers map[string]bool) homeOwned {
	out := homeOwned{Routing: o.Routing, Extensions: map[string]homeModelRules{}}
	for _, r := range o.Stops {
		if r.By == "key" || slices.Contains(accounts, r.ID) {
			out.Stops = append(out.Stops, r)
		}
	}
	out.Routing.Chains = nil
	for name, steps := range o.Routing.Chains {
		var kept []route.Step
		for _, s := range steps {
			named := len(s.Accounts) > 0
			s.Accounts = slices.DeleteFunc(slices.Clone(s.Accounts), func(id string) bool { return !slices.Contains(accounts, id) })
			if gets := named && len(s.Accounts) > 0 || !named && providers[s.Provider]; gets && route.ValidateChain(name, append(kept, s), nil) == nil {
				kept = append(kept, s)
			}
		}
		if len(kept) > 0 {
			if out.Routing.Chains == nil {
				out.Routing.Chains = map[string][]route.Step{}
			}
			out.Routing.Chains[name] = kept
		}
	}
	for id, rules := range o.Extensions {
		if providers[id] {
			out.Extensions[id] = rules
		}
	}
	return out
}

func (c *Core) setDeviceGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GroupRevision   *string         `json:"group_revision"`
		AccessRevisions json.RawMessage `json:"access_revisions"`
		Name            string          `json:"name"`
		Devices         []string        `json:"devices"`
		ClientKeyIDs    *[]string       `json:"client_key_ids"`
		AllClientKeys   bool            `json:"all_client_keys"`
		deviceLimit
	}
	if !respond.ReadStrict(w, r, &req) {
		return
	}
	accounts, err := c.chosenAccounts(req.LimitedTo)
	if err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	var revisions map[string]string
	if len(req.AccessRevisions) != 0 {
		if req.GroupRevision == nil || json.Unmarshal(req.AccessRevisions, &revisions) != nil || revisions == nil ||
			slices.ContainsFunc(req.Devices, func(id string) bool { return revisions[id] == "" }) {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "send group_revision and an access_revision for each selected device in access_revisions")
			return
		}
	}
	result, err := c.home.SetGroup(management.DeviceGroup{
		AccessRevisions: revisions,
		Name:            req.Name, GroupRevision: req.GroupRevision, Devices: req.Devices,
		LimitedTo: accounts, ClientKeyIDs: req.ClientKeyIDs, AllClientKeys: req.AllClientKeys,
	})
	if !writeLinkError(w, err, "computer or group") {
		respond.JSON(w, http.StatusOK, result)
	}
}
