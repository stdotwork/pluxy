package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/management"
)

const providersSettle = 3 * time.Minute

var providersPoll = 500 * time.Millisecond

func runDeviceProviders(x *invocation) error {
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil {
		return err
	}
	found, err := findDevice(r, x.args[0])
	if err != nil {
		return err
	}
	var d management.DeviceReply
	return x.call(http.MethodPost, management.DevicePath(found.ID)+"/providers", nil, nil, &d, func() {
		if len(d.Device.MissingProviders) == 0 {
			x.printf("%s has every provider the accounts it gets need\n", x.cell(d.Device.Name))
			return
		}
		x.printf("asked %s to install the providers it lacks now: pluxy device show %s says how it gets on\n", x.cell(d.Device.Name), x.cell(d.Device.Name))
	})
}

func runLinkProviders(x *invocation) error {
	s, err := settleProviders(x, management.InstallProvidersRequest{}, nil)
	if err != nil {
		return err
	}
	var allow []management.ProviderConsent
	var refused error
	for _, p := range s.Providers {
		if p.Gate == nil {
			continue
		}
		if err := x.agree(*p.Gate, false); err != nil {
			refused = err
			continue
		}
		allow = append(allow, management.ProviderConsent{ID: p.ID, SHA256: p.Gate.SHA256})
	}
	if len(allow) > 0 {
		link := pinLink(s)
		if s, err = settleProviders(x, management.InstallProvidersRequest{Allow: allow}, &link); err != nil {
			return err
		}
	}
	if x.json {
		b, err := json.Marshal(s)
		if err != nil {
			return err
		}
		if err := x.emit("%s\n", b); err != nil {
			return err
		}
	} else {
		printProviders(x, s.Providers)
	}
	if refused != nil {
		return refused
	}
	if providersBusy(s.Providers) {
		return waitingError{"provider installation has not finished yet. Run pluxy link status to check progress"}
	}
	if len(s.Providers) > 0 {
		return fmt.Errorf("this device still lacks %s its home's accounts need", countOf(len(s.Providers), "provider", "providers"))
	}
	return nil
}

func providersBusy(providers []management.MissingProvider) bool {
	return slices.ContainsFunc(providers, func(p management.MissingProvider) bool {
		return p.State == management.ProviderQueued || p.State == management.ProviderInstalling
	})
}

func checkProviderLink(s management.LinkStatus, link *pinnedLink) error {
	const next = ". Check pluxy link status before retrying pluxy link providers"
	if s.State != management.LinkLinked {
		return changeRefused{"could not confirm provider installation because this device is no longer linked to its home" + next}
	}
	if link != nil && !link.is(s) {
		return changeRefused{"could not confirm provider installation because the link to your home changed" + next}
	}
	return nil
}

func settleProviders(x *invocation, req management.InstallProvidersRequest, link *pinnedLink) (management.LinkStatus, error) {
	var s management.LinkStatus
	if _, err := x.client.Call(x.ctx, http.MethodPost, "/link/providers", nil, req, &s); err != nil {
		return s, err
	}
	if err := checkProviderLink(s, link); err != nil {
		return s, err
	}
	pinned := pinLink(s)
	for until := time.Now().Add(providersSettle); time.Now().Before(until); {
		select {
		case <-x.ctx.Done():
			return s, x.ctx.Err()
		case <-time.After(providersPoll):
		}
		s = management.LinkStatus{}
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &s); err != nil {
			return s, err
		}
		if err := checkProviderLink(s, &pinned); err != nil {
			return s, err
		}
		if !providersBusy(s.Providers) {
			break
		}
	}
	return s, nil
}

func printProviders(x *invocation, providers []management.MissingProvider) {
	if len(providers) == 0 {
		x.printf("this device has every provider its home's accounts need\n")
		return
	}
	rows := [][]string{{"MISSING PROVIDER", "STATE", "WHY"}}
	for _, p := range providers {
		rows = append(rows, []string{x.cell(p.ID), providerState(p.State), dash(x.cell(p.Why))})
	}
	x.table(rows)
}

func providerState(state string) string {
	switch state {
	case management.ProviderQueued:
		return "waiting to be installed"
	case management.ProviderInstalling:
		return "installing"
	case management.ProviderFailed:
		return "failed, tries again"
	case management.ProviderNeedsOK:
		return "needs your OK on the device: pluxy link providers"
	case management.ProviderNeedsUpdate:
		return "needs a newer pluxy on the device"
	case management.ProviderUnavailable:
		return "nowhere to get it from"
	case management.ProviderOff:
		return "turned off"
	case management.ProviderNotRunning:
		return "installed but not running"
	}
	return "missing"
}
