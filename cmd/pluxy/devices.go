package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/bounded"
)

var linkWait = time.Second

func init() {
	commands = append(commands, deviceCommands()...)
	commandExamples["device list"] = []example{{"pluxy device list", "the linked devices, online or not, the link requests waiting and the join codes still good"}}
	commandExamples["device add"] = []example{
		{"pluxy device add", "link one computer in the next 10 minutes"},
		{"pluxy device add --computers 30 --for 12h", "link 30 computers in the next 12 hours"},
	}
	commandExamples["device code revoke"] = []example{{"pluxy device code revoke 3f9a1c07", "end the join code with this ID"}}
	commandExamples["device close"] = []example{{"pluxy device close", "stop taking link requests and end every join code before the time is up"}}
	commandExamples["device approve"] = []example{
		{"pluxy device approve amber-otter-maple", "link the device that shows this match phrase"},
		{"pluxy device approve amber-otter-maple --accounts work-claude", "link it with only this account"},
	}
	commandExamples["device decline"] = []example{{"pluxy device decline amber-otter-maple", "turn the request with this match phrase down"}}
	commandExamples["device show"] = []example{{"pluxy device show laptop", "the accounts and packages of the device named laptop, and their state"}}
	commandExamples["device remove"] = []example{{"pluxy device remove laptop", "unlink the device named laptop"}}
	commandExamples["link"] = []example{
		{"pluxy link", "look for homes on the machines your networks see, such as your tailnet, and offer to link to one"},
		{"pluxy link http://192.168.1.20:7589", "ask the pluxy at that address to be this computer's home, and wait for the answer; on a computer linked already, the address its home moved to"},
		{"pluxy link pxj_...", "link with the join code pluxy device add printed on the home"},
		{"pluxy link server-x --no-wait --json", "ask the pluxy at server-x port 7589, print the request as JSON and stop"},
	}
	commandExamples["device accounts"] = []example{{"pluxy device accounts laptop work-claude,work-codex", "lend the laptop only these two accounts"}}
	commandExamples["link status"] = []example{{"pluxy link status", "the home this pluxy is linked to, and whether it is online"}}
	commandExamples["unlink"] = []example{{"pluxy unlink", "unlink from the home, or withdraw a request still waiting"}}
	commandExamples["home take-over"] = []example{{"pluxy home take-over ./backup/credentials", "make this pluxy the home: unlink from the old one and take the sign-ins in its credentials folder copy"}}
	for _, words := range []string{"device approve", "device decline", "device show", "device remove", "device accounts"} {
		listingSteps[words] = listingStep{status: http.StatusNotFound, next: "pluxy device list shows the devices and the link requests"}
	}
}

func deviceCommands() []command {
	return []command{
		{words: "device list", aliases: []string{"devices"}, routes: []string{"GET /devices"}, summary: "the devices linked to this pluxy, its home, and the link requests waiting for an answer",
			run: runDevices},
		{words: "device add", aliases: []string{"devices add"}, routes: []string{"POST /devices/linking", "POST /devices/codes"},
			summary: "link other computers to this pluxy: prints a join code to run pluxy link with there; for one computer it also takes link requests for a while, to approve by their match phrase",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.DurationVar(&o.linkFor, "for", 0, "how long, such as 30m (default 10m, or 1h for several computers; at most 720h, and past 1h only the code links)")
				fs.IntVar(&o.computers, "computers", 1, "how many computers the join code links, at most 1000")
				fs.StringVar(&o.linkAddress, "address", "", "one more address of this pluxy for the join code, such as https://pluxy.example.com")
			},
			run: runDevicesAdd},
		{words: "device code revoke", args: []string{"code"}, routes: []string{"DELETE /devices/codes/{id}"}, summary: "end a join code, named by its ID; the computers it linked stay linked",
			run: func(x *invocation) error {
				return x.call(http.MethodDelete, management.JoinCodePath(strings.TrimSpace(x.args[0])), nil, nil, nil, func() { x.printf("join code %s links no more computers\n", x.args[0]) })
			}},
		{words: "device close", aliases: []string{"devices close"}, routes: []string{"DELETE /devices/linking"}, summary: "stop taking link requests now, decline those still waiting, and end every join code",
			run: func(x *invocation) error {
				var l management.LinkingClosed
				return x.call(http.MethodDelete, "/devices/linking", nil, nil, &l, func() {
					x.printf("link requests are closed\n")
					if l.CodesRevoked > 0 {
						x.printf("%s no more computers\n", countOf(l.CodesRevoked, "join code links", "join codes link"))
					}
				})
			}},
		{words: "device approve", aliases: []string{"devices approve"}, args: []string{"match"}, routes: []string{"GET /devices", "POST /devices/requests/{id}/approve"},
			summary: "approve a link request, named by the match phrase the device shows (or its name or request ID): the device links to this pluxy",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.deviceAccounts, "accounts", "", "the accounts it gets: all, none or IDs (id,id) (default: all, or what it got before)")
			},
			run: func(x *invocation) error { return runAnswer(x, "approve") }},
		{words: "device decline", aliases: []string{"devices decline"}, args: []string{"match"}, routes: []string{"GET /devices", "POST /devices/requests/{id}/decline"},
			summary: "decline a link request, named by its match phrase (or the device's name or the request ID)",
			run:     func(x *invocation) error { return runAnswer(x, "decline") }},
		{words: "device show", aliases: []string{"devices show"}, args: []string{"device"}, routes: []string{"GET /devices"},
			summary: "a linked device, named by its name or ID: its own accounts and packages and their state, as it last reported them",
			run:     runDeviceShow},
		{words: "device accounts", aliases: []string{"devices accounts"}, args: []string{"device", "all|none|ids"}, routes: []string{"GET /devices", "PATCH /devices/{id}"},
			summary: "choose which accounts a device gets: all (the default), none, or only these account IDs (id,id); one it loses is removed there",
			run:     runDeviceAccounts},
		{words: "device remove", aliases: []string{"devices remove"}, args: []string{"device"}, routes: []string{"GET /devices", "DELETE /devices/{id}"},
			summary: "unlink a device, named by its name or ID: its link token stops working, and a device online is told at once",
			run:     runDevicesRemove},
		{words: "link", args: []string{"home"}, optional: true, routes: []string{"GET /link/homes", "POST /link", "GET /link", "DELETE /link"},
			summary: "link this pluxy to your home, the pluxy at the address given (http://host:port, https://host, or host[:port] for http on port 7589), or with no address one found on the machines your networks see: prints a match phrase to approve on the home, then waits until it is answered. A join code made on the home, or - to read one from standard input, links at once. On a pluxy linked already, the new address of its home: the link stays",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.linkName, "name", "", "the name the home shows for this computer (default: its host name)")
				fs.BoolVar(&o.noWait, "no-wait", false, "print the match phrase and stop (exit 7), leaving the request to be answered on the home; pluxy link status shows the result")
				fs.StringVar(&o.moveAccounts, "move-accounts", "", "which accounts already here go to the home: all, none or IDs (id,id); without it you are asked on a terminal, and elsewhere they stay here")
			},
			run: runLink},
		{words: "link status", routes: []string{"GET /link"}, summary: "whether this pluxy is linked to a home, and its connection to it",
			run: func(x *invocation) error {
				var s management.LinkStatus
				return x.call(http.MethodGet, "/link", nil, nil, &s, func() { printLinkStatus(x, s) })
			}},
		{words: "home take-over", args: []string{"backup"}, routes: []string{"POST /home/take-over"},
			summary: "make this pluxy the home after its old home is gone for good: unlink from the old home, and take the sign-ins in the backup folder (a copy of the old home's credentials folder) as this pluxy's own; then other devices run pluxy unlink and pluxy link to this pluxy",
			run:     runHomeTakeOver},
		{words: "unlink", routes: []string{"DELETE /link"}, summary: "unlink this pluxy from its home, or withdraw a link request still waiting; the home is told when it can be reached",
			run: func(x *invocation) error {
				var r management.UnlinkReply
				return x.call(http.MethodDelete, "/link", nil, nil, &r, func() {
					if r.Ended == nil || r.Ended.Home == nil {
						x.printf("this pluxy is not linked to a home\n")
						return
					}
					x.printf("unlinked from %s\n", x.cell(r.Ended.Home.Name))
					if !r.HomeTold {
						x.eprintf("the home could not be reached, so it still lists this computer: remove it there with pluxy device remove %s\n", x.errCell(r.Name))
					}
				})
			}},
	}
}

func runDevices(x *invocation) error {
	var r management.DevicesReply
	return x.call(http.MethodGet, "/devices", nil, nil, &r, func() {
		if r.Linking.Open && r.Linking.Until != nil {
			x.printf("link requests are taken until %s\n", r.Linking.Until.Local().Format(time.DateTime))
		}
		for _, c := range r.Codes {
			x.printf("join code %s links computers until %s, %d of %d joined: pluxy device code revoke %s ends it\n", c.ID, c.ExpiresAt.Local().Format(time.DateTime), c.Joined, c.Computers, c.ID)
		}
		if len(r.Devices) == 0 && len(r.Requests) == 0 {
			x.printf("no devices are linked to this pluxy; pluxy device add links one\n")
			return
		}
		if len(r.Devices) > 0 {
			joined := slices.ContainsFunc(r.Devices, func(d management.Device) bool { return d.Code != "" })
			rows := [][]string{{"NAME", "STATE", "VERSION", "OS", "LAST SEEN", "ADDRESS", "LAST HOUR", "TODAY", "MISSING PROVIDERS", "ID"}}
			if joined {
				rows[0] = append(rows[0], "JOIN CODE")
			}
			for _, d := range r.Devices {
				hour, today := "-", "-"
				if d.Requests != nil {
					hour, today = strconv.FormatInt(d.Requests.LastHour, 10), strconv.FormatInt(d.Requests.Today, 10)
				}
				state, seen := "offline", "-"
				if d.Online {
					state = "online"
				}
				if d.LastSeen != nil {
					seen = d.LastSeen.Local().Format(time.DateTime)
				}
				rows = append(rows, []string{x.cell(d.Name), state, dash(x.cell(d.Version)), dash(x.cell(osName(d.OS))), seen, dash(d.Address), hour, today, dash(x.cell(strings.Join(d.MissingProviders, ", "))), d.ID})
				if joined {
					rows[len(rows)-1] = append(rows[len(rows)-1], dash(d.Code))
				}
			}
			x.table(rows)
			for _, d := range r.Devices {
				if d.LimitedTo != nil {
					x.printf("%s\n", deviceGets(x, d))
				}
			}
		}
		if len(r.Requests) > 0 {
			if len(r.Devices) > 0 {
				x.printf("\n")
			}
			x.printf("waiting for an answer (pluxy device approve <match>):\n")
			rows := [][]string{{"MATCH", "NAME", "OS", "FROM", "ASKED", "REPLACES"}}
			for _, q := range r.Requests {
				rows = append(rows, []string{q.Match, x.cell(q.Name), dash(x.cell(osName(q.OS))), dash(q.Address), q.AskedAt.Local().Format(time.DateTime), dash(x.cell(q.Replaces))})
			}
			x.table(rows)
		}
		if len(r.Accounts) > 0 && len(r.Devices) > 0 {
			x.printf("\naccounts lent to the devices:\n")
			rows := [][]string{{"ACCOUNT", "LENT", "WHY NOT"}}
			for _, a := range r.Accounts {
				lent := "no"
				if a.Lent {
					lent = "yes"
				}
				rows = append(rows, []string{x.cell(a.ID), lent, dash(x.cell(a.Why))})
			}
			x.table(rows)
		}
	})
}

type addedReply struct {
	*management.LinkingReply
	*management.JoinCodeReply
}

func runDevicesAdd(x *invocation) error {
	o := x.opts
	switch {
	case o.linkFor < 0:
		return usageError{"--for must be a positive duration, such as 10m"}
	case o.computers < 1:
		return usageError{"--computers must be 1 or more"}
	}
	seconds := int(o.linkFor / time.Second)
	var added addedReply
	if o.computers == 1 && o.linkFor <= time.Hour {
		added.LinkingReply = &management.LinkingReply{}
		if _, err := x.client.Call(x.ctx, http.MethodPost, "/devices/linking", nil, management.OpenLinkingRequest{Seconds: seconds}, added.LinkingReply); err != nil {
			return err
		}
	}
	var made management.JoinCodeReply
	_, err := x.client.Call(x.ctx, http.MethodPost, "/devices/codes", nil, management.MakeJoinCodeRequest{Computers: o.computers, Seconds: seconds, Address: o.linkAddress}, &made)
	var refused *management.APIError
	errors.As(err, &refused)
	older := refused != nil && (refused.Status == http.StatusNotFound || refused.Status == http.StatusMethodNotAllowed)
	if older {
		err = fmt.Errorf("the pluxy at %s is older than join codes. Update it, or link without a code: pluxy device add", x.target.url)
	}
	switch {
	case err == nil:
		added.JoinCodeReply = &made
	case added.LinkingReply == nil || o.linkAddress != "" || refused == nil:
		return err
	case !older && refused.Code != "not_reachable":
		x.eprintf("warning: no join code was made: %s\n", x.errCell(refused.Message))
	}
	if x.json {
		b, err := json.Marshal(added)
		if err != nil {
			return err
		}
		return x.emit("%s\n", b)
	}
	if c := added.JoinCodeReply; c != nil {
		x.printf("on the device, run: pluxy link %s\n", c.Join)
		x.printf("this join code links %s until %s and needs no approval, so treat it like a password; to end it sooner: pluxy device code revoke %s\n",
			countOf(c.Code.Computers, "computer", "computers"), c.Code.ExpiresAt.Local().Format(time.DateTime), c.Code.ID)
	}
	if added.LinkingReply != nil {
		if added.JoinCodeReply != nil {
			x.printf("\nwithout the code, a device asks and you approve it:\n")
		}
		printLinking(x, *added.LinkingReply)
	}
	return nil
}

func printLinking(x *invocation, l management.LinkingReply) {
	if l.Until != nil {
		x.printf("devices may ask to link to this pluxy until %s\n", l.Until.Local().Format(time.DateTime))
	}
	switch {
	case l.Reachable:
		x.printf("on the device, run: pluxy link %s (%s)\n", l.Addresses[0].URL, addressKindName(l.Addresses[0].Kind))
		for _, a := range l.Addresses[1:] {
			x.printf("or, at another address of this computer: pluxy link %s (%s)\n", a.URL, addressKindName(a.Kind))
		}
	case l.Why != "":
		x.eprintf("warning: %s\n", noAddressWarning(l.Why, l.Note))
		if l.Note != nil && l.Note.Fix != "" {
			x.eprintf("to fix: %s\n", x.errCell(l.Note.Fix))
		}
		x.eprintf("to open this pluxy to other computers, run: pluxy settings set listen=0.0.0.0:%s (it says when pluxy restart is needed); or share it on your tailnet: pluxy network share tailscale (pluxy network shows each way in)\n", listenPort(x.target.url))
	default:
		x.printf("on the device, run: pluxy link %s\n", homeAddressHint(x.target.url))
	}
	x.printf("then approve the match phrase it shows: pluxy device approve <match>\n")
}

func addressKindName(kind string) string {
	switch kind {
	case management.AddressTailnet:
		return "tailnet"
	case management.AddressHome:
		return "home network"
	}
	return "other network"
}

func noAddressWarning(why string, note *management.NetworkProblem) string {
	switch why {
	case management.WhyLoopback:
		return "this pluxy listens only on this computer, so no other computer can reach it, and no device can link"
	case management.WhyNeedsHTTPS:
		if note != nil {
			return "this pluxy's addresses are on no home network, so a device links to them over plain http only through a network that encrypts them. " + note.Message
		}
		return "this pluxy's addresses are on no home network or tailnet, and a device links to those over plain http only when they are: serve https (Settings, Network, Use HTTPS in the panel) so the addresses are https ones"
	}
	return "this computer has no network address a device could reach this pluxy at, so no device can link"
}

func listenPort(core string) string {
	if u, err := url.Parse(core); err == nil && u.Port() != "" {
		return u.Port()
	}
	return "7589"
}

func homeAddressHint(core string) string {
	u, err := url.Parse(core)
	if err != nil || u.Host == "" {
		return "<this computer's address>"
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); thismachine.IsLoopback(host) || err == nil && ip.IsUnspecified() {
		host = "<this computer's address>"
	}
	port := u.Port()
	if port == "" {
		return u.Scheme + "://" + host
	}
	return u.Scheme + "://" + host + ":" + port
}

func runAnswer(x *invocation, verb string) error {
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil {
		return err
	}
	key := strings.TrimSpace(x.args[0])
	var found []management.LinkRequest
	for _, q := range r.Requests {
		if q.Match == key || q.ID == key {
			found = []management.LinkRequest{q}
			break
		}
		if q.Name == key {
			found = append(found, q)
		}
	}
	switch len(found) {
	case 0:
		return notFoundError{fmt.Sprintf("no link request %q is waiting; pluxy device list shows them", key)}
	case 1:
	default:
		return usageError{fmt.Sprintf("%d link requests come from devices named %q: name one by its match phrase", len(found), key)}
	}
	q := found[0]
	if verb == "decline" {
		return x.call(http.MethodPost, management.LinkRequestPath(q.ID, verb), nil, nil, nil, func() {
			x.printf("declined the link request of %s (%s)\n", x.cell(q.Name), q.Match)
		})
	}
	var body any
	if x.opts.deviceAccounts != "" {
		body = chosenLimit(x.opts.deviceAccounts)
	}
	var d management.DeviceReply
	return x.call(http.MethodPost, management.LinkRequestPath(q.ID, verb), nil, body, &d, func() {
		x.printf("%s is linked to this pluxy (match %s)\n", x.cell(d.Device.Name), d.Device.Match)
		if q.Replaces != "" {
			x.printf("it took the place of %s, which is unlinked\n", x.cell(q.Replaces))
		}
		if d.Device.LimitedTo != nil {
			x.printf("%s\n", deviceGets(x, d.Device))
		}
	})
}

func runDevicesRemove(x *invocation) error {
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil {
		return err
	}
	found, err := findDevice(r, x.args[0])
	if err != nil {
		return err
	}
	var d management.DeviceRemoved
	return x.call(http.MethodDelete, management.DevicePath(found.ID), nil, nil, &d, func() {
		x.printf("unlinked %s\n", x.cell(d.Device.Name))
		printKeysLeft(x, d.Keys)
	})
}

func printKeysLeft(x *invocation, keys []management.LentKey) {
	if len(keys) == 0 {
		return
	}
	x.printf("it was lent these accounts, whose keys keep working on it until they are replaced:\n")
	for _, k := range keys {
		x.printf("  %s  %s (%s): %s\n", x.cell(k.ID), x.cell(k.Name), x.cell(k.Extension), x.cell(k.Why))
	}
	x.printf("replace each key at its provider, then in pluxy: pluxy account set <id> api_key=- (or pluxy account login <id> for a sign-in)\n")
}

func chosenLimit(choice string) management.DeviceLimit {
	ids := []string{}
	switch choice {
	case "all":
		return management.DeviceLimit{}
	case "none":
	default:
		ids = strings.Split(choice, ",")
	}
	return management.DeviceLimit{LimitedTo: &ids}
}

func runDeviceAccounts(x *invocation) error {
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil {
		return err
	}
	found, err := findDevice(r, x.args[0])
	if err != nil {
		return err
	}
	var d management.DeviceLimited
	return x.call(http.MethodPatch, management.DevicePath(found.ID), nil, chosenLimit(x.args[1]), &d, func() {
		x.printf("%s\n", deviceGets(x, d.Device))
		if d.Device.LimitedTo == nil {
			return
		}
		x.printf("an account added later is not among them until you name it here too\n")
		if !d.Device.Online {
			x.printf("it is offline now, so an account it had stays there until it connects again\n")
		}
		printKeysLeft(x, d.Keys)
	})
}

func deviceGets(x *invocation, d management.Device) string {
	switch {
	case d.LimitedTo == nil:
		return x.cell(d.Name) + " gets every account this pluxy lends"
	case len(*d.LimitedTo) == 0:
		return x.cell(d.Name) + " gets no accounts"
	}
	return x.cell(d.Name) + " gets only " + x.cell(joinNames(*d.LimitedTo))
}

func findDevice(r management.DevicesReply, key string) (management.Device, error) {
	key = strings.TrimSpace(key)
	var found []management.Device
	for _, d := range r.Devices {
		if d.ID == key {
			return d, nil
		}
		if d.Name == key {
			found = append(found, d)
		}
	}
	switch len(found) {
	case 0:
		return management.Device{}, notFoundError{fmt.Sprintf("no device %q is linked to this pluxy; pluxy device list shows them", key)}
	case 1:
		return found[0], nil
	}
	return management.Device{}, usageError{fmt.Sprintf("%d devices are named %q: name one by its ID", len(found), key)}
}

func runDeviceShow(x *invocation) error {
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil {
		return err
	}
	d, err := findDevice(r, x.args[0])
	if err != nil {
		return err
	}
	if x.json {
		b, err := json.Marshal(d)
		if err != nil {
			return err
		}
		return x.emit("%s\n", b)
	}
	state := "offline"
	if d.Online {
		state = "online"
	}
	x.printf("%s (%s), %s, pluxy %s on %s\n", x.cell(d.Name), d.ID, state, dash(x.cell(d.Version)), dash(x.cell(osName(d.OS))))
	if d.LimitedTo != nil {
		x.printf("%s\n", deviceGets(x, d))
	}
	if d.Code != "" {
		x.printf("it joined with join code %s at %s\n", d.Code, d.LinkedAt.Local().Format(time.DateTime))
	}
	s := d.Status
	if s == nil {
		x.printf("it has not reported its accounts and packages since this pluxy started: a device reports them each time it connects, unless its pluxy is older than this one\n")
		return nil
	}
	x.printf("as it reported at %s:\n", s.ReportedAt.Local().Format(time.DateTime))
	if len(s.Accounts) == 0 && s.MoreAccounts == 0 {
		x.printf("\nno accounts\n")
	} else {
		x.printf("\n")
		rows := [][]string{{"ACCOUNT", "NAME", "PROVIDER", "FROM", "STATE", "WHY"}}
		for _, a := range s.Accounts {
			st := a.State
			if a.Disabled {
				st += " (turned off)"
			}
			from := "this device"
			if a.Source == "home" {
				from = "the home"
			}
			rows = append(rows, []string{x.cell(a.ID), x.cell(a.Name), dash(x.cell(a.Extension)), from, x.cell(st), dash(x.cell(a.Reason))})
		}
		x.table(rows)
		if s.MoreAccounts > 0 {
			x.printf("and %d more accounts it did not send\n", s.MoreAccounts)
		}
	}
	if len(s.Packages) == 0 && s.MorePackages == 0 {
		x.printf("\nno packages\n")
		return nil
	}
	x.printf("\n")
	rows := [][]string{{"PACKAGE", "VERSION", "STATE", "ERROR"}}
	for _, p := range s.Packages {
		rows = append(rows, []string{x.cell(p.ID), dash(x.cell(p.Version)), x.cell(p.State), dash(x.cell(p.Error))})
	}
	x.table(rows)
	if s.MorePackages > 0 {
		x.printf("and %d more packages it did not send\n", s.MorePackages)
	}
	return nil
}

func runLink(x *invocation) error {
	if err := checkMoveAccounts(x); err != nil {
		return err
	}
	if len(x.args) > 0 && x.args[0] == "-" {
		home, err := readHome(x)
		if err != nil {
			return err
		}
		return linkTo(x, home)
	}
	if len(x.args) > 0 && strings.TrimSpace(x.args[0]) != "" {
		return linkTo(x, x.args[0])
	}
	if !x.prompts() {
		return listHomes(x)
	}
	address, err := chooseHome(x, x.asker())
	if err != nil || address == "" {
		return err
	}
	return linkTo(x, address)
}

func lineAsker(x *invocation) func(string) (string, error) {
	r := bufio.NewReader(x.stdin)
	return func(prompt string) (string, error) {
		x.eprintf("%s", prompt)
		line, err := r.ReadString('\n')
		if err != nil && line == "" {
			x.eprintf("\n")
			return "", errors.New("standard input ended, so nothing was linked")
		}
		return strings.TrimSpace(line), nil
	}
}

func findHomes(x *invocation) (management.HomesNearby, []byte, error) {
	x.eprintf("looking for pluxy homes on the machines your networks see…\n")
	var h management.HomesNearby
	body, err := x.client.Call(x.ctx, http.MethodGet, "/link/homes", nil, nil, &h)
	return h, body, err
}

func listHomes(x *invocation) error {
	h, body, err := findHomes(x)
	if err != nil {
		return err
	}
	if x.json {
		return x.writeBody(body)
	}
	if len(h.Homes) > 0 {
		rows := [][]string{{"NAME", "MACHINE", "ADDRESS", "LINK REQUESTS", "FOUND THROUGH"}}
		for _, home := range h.Homes {
			rows = append(rows, []string{x.cell(home.Name), x.cell(home.Machine), home.Address, linkRequestsWord(home.Link), x.cell(home.MethodLabel)})
		}
		x.table(rows)
	}
	for _, line := range duplicateHomes(x, h.Homes) {
		x.eprintf("%s\n", line)
	}
	sayHomesFound(x, h)
	if len(h.Homes) > 0 {
		x.eprintf("to link to one, run: pluxy link <address>\n")
	}
	return nil
}

func linkRequestsWord(l string) string {
	if l == management.LinkOpen {
		return "taken"
	}
	return "not taken now"
}

func sayHomesFound(x *invocation, h management.HomesNearby) {
	if h.Note != nil && h.Note.Code != management.HomesHTTPSOnly {
		sayHomesNote(x, *h.Note)
		return
	}
	stopped := h.Checked < h.Online
	switch {
	case stopped && len(h.Homes) == 0:
		x.eprintf("found no pluxy home on the %s pluxy looked at, of the %d online, and stopped there: to reach another one, give its address\n", countOf(h.Checked, "machine", "machines"), h.Online)
	case stopped:
		x.eprintf("pluxy looked at %d of the %d machines online and stopped there: to reach another one, give its address\n", h.Checked, h.Online)
	case h.Unanswered == 0 && len(h.Homes) == 0:
		x.eprintf("found no pluxy home on the %s online\n", countOf(h.Online, "other machine", "other machines"))
	}
	if h.Unanswered > 0 {
		x.eprintf("%s, so pluxy cannot tell whether a home runs there: try again in a moment, or give your home's address\n", unansweredMachines(h))
	}
	if h.Note != nil {
		sayHomesNote(x, *h.Note)
	}
}

func sayHomesNote(x *invocation, n management.NetworkProblem) {
	x.eprintf("%s\n", x.errCell(n.Message))
	if n.Fix != "" {
		x.eprintf("to fix: %s\n", x.errCell(n.Fix))
	}
}

func unansweredMachines(h management.HomesNearby) string {
	switch {
	case h.Online == 1:
		return "the one machine online did not answer in time"
	case h.Unanswered == h.Online:
		return fmt.Sprintf("none of the %d machines online answered in time", h.Online)
	}
	return fmt.Sprintf("%s of the %d online did not answer in time", countOf(h.Unanswered, "machine", "machines"), h.Online)
}

func duplicateHomes(x *invocation, homes []management.HomeNearby) []string {
	machines := map[string][]string{}
	var order []string
	for _, h := range homes {
		if !h.DuplicateID {
			continue
		}
		if _, ok := machines[h.CoreID]; !ok {
			order = append(order, h.CoreID)
		}
		machines[h.CoreID] = append(machines[h.CoreID], x.errCell(h.Machine))
	}
	var out []string
	for _, id := range order {
		out = append(out, joinNames(machines[id])+" claim to be the same home: only one can be, so check which is yours before you link")
	}
	return out
}

func homeLine(x *invocation, h management.HomeNearby) string {
	line := x.errCell(h.Name)
	if h.Machine != "" && h.Machine != h.Name {
		line += " on " + x.errCell(h.Machine)
	}
	line += " at " + h.Address + ", found through " + x.errCell(h.MethodLabel)
	if h.Link != management.LinkOpen {
		line += ", not taking link requests now"
	}
	if h.DuplicateID {
		line += " (another machine claims to be this same home: check which is yours)"
	}
	return line
}

func chooseHome(x *invocation, ask func(string) (string, error)) (string, error) {
	h, _, err := findHomes(x)
	if err != nil {
		return "", err
	}
	var open, closed []management.HomeNearby
	for _, home := range h.Homes {
		if home.Link == management.LinkOpen {
			open = append(open, home)
		} else {
			closed = append(closed, home)
		}
	}
	if len(h.Homes) == 0 {
		sayHomesFound(x, h)
		return "", notFoundError{"found no home to link to: give its address, as in pluxy link http://192.168.1.20:7589"}
	}
	for i, home := range open {
		prefix := "  "
		if len(open) > 1 {
			prefix = fmt.Sprintf("  %d. ", i+1)
		}
		x.eprintf("%s%s\n", prefix, homeLine(x, home))
	}
	for _, home := range closed {
		x.eprintf("  %s\n", homeLine(x, home))
	}
	sayHomesFound(x, h)
	switch len(open) {
	case 0:
		return "", &management.APIError{Status: http.StatusConflict, Code: "link_closed",
			Message: "no home found takes link requests now: run pluxy device add on your home, then pluxy link here again"}
	case 1:
		for {
			a, err := ask(fmt.Sprintf("Link to %s? [Y/n]: ", x.errCell(open[0].Name)))
			if err != nil {
				return "", err
			}
			switch strings.ToLower(a) {
			case "", "y", "yes":
				return open[0].Address, nil
			case "n", "no":
				x.eprintf("nothing linked\n")
				return "", nil
			}
			x.eprintf("Answer y or n.\n")
		}
	}
	for {
		a, err := ask(fmt.Sprintf("Which home? [1-%d]: ", len(open)))
		if err != nil {
			return "", err
		}
		if n, err := strconv.Atoi(a); err == nil && n >= 1 && n <= len(open) {
			return open[n-1].Address, nil
		}
		x.eprintf("Answer a number from 1 to %d.\n", len(open))
	}
}

func readHome(x *invocation) (string, error) {
	lines := newLineReader(x.stdin, x.terminal(), x.stderr)
	defer lines.close()
	if x.prompts() {
		x.eprintf("join code: ")
	}
	r, err := lines.next(x.ctx)
	switch {
	case err != nil:
		return "", err
	case !r.ok || r.tooLong || strings.TrimSpace(r.text) == "":
		return "", usageError{"pluxy link - reads a join code or a home's address from one line of standard input, which had none"}
	}
	return r.text, nil
}

func linkTo(x *invocation, address string) error {
	var s management.LinkStatus
	body, err := x.client.Call(x.ctx, http.MethodPost, "/link", nil, management.LinkToHomeRequest{Address: address, Name: x.opts.linkName}, &s)
	if err != nil {
		return err
	}
	if s.State == management.LinkLinked && !strings.HasPrefix(strings.TrimSpace(address), management.JoinCodePrefix) {
		if x.json {
			return x.writeBody(body)
		}
		x.printf("still linked to your home, %s, which this pluxy now knows at %s\n", x.cell(s.Home.Name), address)
		return nil
	}
	if s.State == management.LinkWaiting {
		home := "the home"
		if s.Home != nil {
			home = fmt.Sprintf("%s (%s)", x.errCell(s.Home.Name), s.Home.Address)
		}
		x.eprintf("asked %s to link this pluxy\n", home)
		x.eprintf("match phrase: %s\n", s.Match)
		x.eprintf("on the home, check that it shows the same phrase, then run: pluxy device approve %s\n", s.Match)
		if x.opts.noWait {
			if x.json {
				if err := x.writeBody(body); err != nil {
					return err
				}
			}
			return waitingError{"waiting for the home to answer the link request: pluxy link status shows the result"}
		}
	}
	for s.State == management.LinkWaiting {
		select {
		case <-x.ctx.Done():
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = x.client.Call(ctx, http.MethodDelete, "/link", nil, nil, nil)
			return errors.New("stopped waiting: the link request was withdrawn")
		case <-time.After(linkWait):
		}
		if body, err = x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &s); err != nil && x.ctx.Err() == nil {
			return err
		}
	}
	if s.State != management.LinkLinked {
		msg := "the link request ended"
		if s.Ended != nil && s.Ended.Message != "" {
			msg = s.Ended.Message
		}
		if s.Ended != nil && s.Ended.Why == management.EndedDeclined {
			return &management.APIError{Status: http.StatusConflict, Code: "refused", Message: msg}
		}
		return errors.New(msg)
	}
	return x.linked(s, body)
}

func (x *invocation) linked(s management.LinkStatus, body []byte) error {
	if !x.json {
		x.printf("linked to your home, %s\n", x.cell(s.Home.Name))
	}
	give := x.accountsToGive(s.AccountsHere)
	for _, a := range give {
		only := false
		if _, err := x.client.Call(x.ctx, http.MethodPatch, accountPath(a.ID), nil, management.AccountPatch{OnlyHere: &only}, nil); err != nil {
			return fmt.Errorf("this pluxy is linked, but account %s stays here: %w", x.errCell(accountShown(a.ID, a.Name)), err)
		}
	}
	if x.json {
		if len(give) > 0 {
			var err error
			if body, err = x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, nil); err != nil {
				return err
			}
		}
		return x.writeBody(body)
	}
	if len(give) > 0 {
		x.printf("%s to your home now: pluxy link status shows any that could not\n", countOf(len(give), "account goes", "accounts go"))
	}
	return nil
}

func checkMoveAccounts(x *invocation) error {
	want := x.opts.moveAccounts
	if want == "" || want == "none" {
		return nil
	}
	if x.opts.noWait {
		return usageError{"--move-accounts needs the link to be answered, which --no-wait does not wait for: once linked, run pluxy account set <id> only_here=false for each account to give to the home"}
	}
	if want == "all" {
		return nil
	}
	var r management.AccountsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &r); err != nil {
		return err
	}
	for _, id := range strings.Split(want, ",") {
		if !slices.ContainsFunc(r.Accounts, func(a management.Account) bool { return a.ID == id && a.Source == "login" }) {
			return usageError{fmt.Sprintf("--move-accounts names %q, which is not an account signed in on this computer: give all, none or IDs pluxy account list shows, as in id,id", id)}
		}
	}
	return nil
}

func (x *invocation) accountsToGive(here []management.AccountHere) []management.AccountHere {
	here = slices.DeleteFunc(slices.Clone(here), func(a management.AccountHere) bool { return !a.OnlyHere })
	want := x.opts.moveAccounts
	switch {
	case len(here) == 0 || want == "none":
		return nil
	case want == "all":
		return here
	case want != "":
		ids := strings.Split(want, ",")
		return slices.DeleteFunc(here, func(a management.AccountHere) bool { return !slices.Contains(ids, a.ID) })
	case !x.prompts():
		x.eprintf("%s only: %s. To give one to your home, which lends it to your other computers, run: pluxy account set <id> only_here=false\n",
			countOf(len(here), "account stays on this computer", "accounts stay on this computer"), joinNames(accountsNamed(x.errCell, here)))
		return nil
	}
	x.eprintf("this computer already has accounts of its own:\n")
	for i, name := range accountsNamed(x.errCell, here) {
		x.eprintf("  %d. %s\n", i+1, name)
	}
	x.eprintf("your home can take them: it then renews them and lends them to this computer and your others\n")
	for {
		a, err := x.asker()("Which ones? [all, none, or numbers such as 1,3] (none): ")
		if err != nil {
			return nil
		}
		if picked, ok := pickAccounts(a, here); ok {
			return picked
		}
		x.eprintf("Answer all, none, or numbers from 1 to %d.\n", len(here))
	}
}

func pickAccounts(answer string, from []management.AccountHere) ([]management.AccountHere, bool) {
	switch strings.ToLower(answer) {
	case "", "none", "no", "n":
		return nil, true
	case "all", "yes", "y":
		return from, true
	}
	picked := map[int]bool{}
	for _, word := range strings.FieldsFunc(answer, func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := strconv.Atoi(word)
		if err != nil || n < 1 || n > len(from) {
			return nil, false
		}
		picked[n-1] = true
	}
	var out []management.AccountHere
	for i, a := range from {
		if picked[i] {
			out = append(out, a)
		}
	}
	return out, true
}

func accountsNamed(show func(string) string, list []management.AccountHere) []string {
	var out []string
	for _, a := range list {
		out = append(out, show(accountShown(a.ID, a.Name)))
	}
	return out
}

func printAccountsHere(x *invocation, here []management.AccountHere) {
	var only []management.AccountHere
	for _, a := range here {
		if a.OnlyHere {
			only = append(only, a)
		}
		if a.NotMoved != "" {
			x.printf("account %s: %s\n", x.cell(accountShown(a.ID, a.Name)), x.cell(a.NotMoved))
		}
	}
	if len(only) > 0 {
		x.printf("only on this computer: %s (pluxy account set <id> only_here=false gives one to your home)\n", joinNames(accountsNamed(x.cell, only)))
	}
}

func printLinkRequests(x *invocation, requests []management.LinkRequest) {
	for _, r := range requests {
		name := x.cell(r.Name)
		if r.OS != "" {
			name += " (" + x.cell(osName(r.OS)) + ")"
		}
		x.printf("%s asks to link to this pluxy, match phrase %s: when the device shows the same, run pluxy device approve %s\n", name, r.Match, r.Match)
	}
}

func printLinkStatus(x *invocation, s management.LinkStatus) {
	switch s.State {
	case management.LinkLinked:
		x.printf("linked to your home, %s (%s)\n", x.cell(s.Home.Name), s.Home.Address)
		line := "connection: " + s.Connection
		if s.Since != nil {
			line += " since " + s.Since.Local().Format(time.DateTime)
		}
		x.printf("%s\n", line)
		if s.Home.Version != "" {
			x.printf("home version: %s\n", x.cell(s.Home.Version))
		}
		if s.LastError != "" && s.Connection != management.ConnectionOnline {
			x.printf("last error: %s\n", x.cell(s.LastError))
		}
		if s.Connection == management.ConnectionOffline {
			x.printf("if your home has a new address, run: pluxy link <address>\n")
		}
		if len(s.Addresses) > 1 {
			x.printf("addresses of your home:\n")
			for _, a := range s.Addresses {
				x.printf("  %s\n", homeAddressLine(x, a))
			}
		}
		if s.LinkedAt != nil {
			x.printf("linked: %s", s.LinkedAt.Local().Format(time.DateTime))
			if s.Match != "" {
				x.printf(", match %s", s.Match)
			}
			x.printf("\n")
		}
		printAccountsHere(x, s.AccountsHere)
	case management.LinkWaiting:
		x.printf("waiting for %s (%s) to approve: match phrase %s\n", x.cell(s.Home.Name), s.Home.Address, s.Match)
		if s.ExpiresAt != nil {
			x.printf("the request expires at %s\n", s.ExpiresAt.Local().Format(time.DateTime))
		}
	default:
		x.printf("not linked to a home\n")
		if e := s.Ended; e != nil {
			home := "the home"
			if e.Home != nil && e.Home.Name != "" {
				home = x.cell(e.Home.Name)
			}
			switch e.Why {
			case management.EndedUnlinkedByHome:
				x.printf("unlinked by home %s at %s\n", home, e.At.Local().Format(time.DateTime))
			case management.EndedUnlinked:
				x.printf("unlinked here from %s at %s\n", home, e.At.Local().Format(time.DateTime))
			case management.EndedDeclined:
				x.printf("%s declined the link request at %s\n", home, e.At.Local().Format(time.DateTime))
			default:
				x.printf("linking to %s ended at %s: %s\n", home, e.At.Local().Format(time.DateTime), x.cell(e.Message))
			}
		}
	}
	x.printf("this pluxy: %s, core id %s\n", x.cell(s.Name), s.CoreID)
}

func homeAddressLine(x *invocation, a management.LinkAddress) string {
	line := x.cell(a.URL)
	switch a.Kind {
	case management.AddressHome:
		line += " (home network)"
	case management.AddressTailnet:
		line += " (Tailscale)"
	}
	switch {
	case a.InUse:
		return line + ", in use"
	case a.Error != "":
		return line + ": " + x.cell(a.Error)
	}
	return line
}

func runHomeTakeOver(x *invocation) error {
	accounts, err := readBackupAccounts(x.args[0])
	if err != nil {
		return err
	}
	var r management.TakeOverReply
	return x.call(http.MethodPost, "/home/take-over", nil, management.TakeOverRequest{Accounts: accounts}, &r, func() {
		if r.Unlinked {
			if r.HomeTold {
				x.printf("unlinked from the old home\n")
			} else {
				x.printf("unlinked from the old home, which could not be told\n")
			}
		}
		x.printf("this pluxy is now a home, with %d sign-ins: %s\n", len(r.Accounts), strings.Join(r.Accounts, ", "))
		if len(r.MovesCancelled) > 0 {
			x.printf("moves to the old home cancelled, as the backup does not hold them: %s; this pluxy keeps and refreshes them\n", strings.Join(r.MovesCancelled, ", "))
		}
		x.printf("other devices: run pluxy unlink, then pluxy link to this pluxy's address\n")
	})
}

func readBackupAccounts(dir string) ([]json.RawMessage, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("the backup folder cannot be read: %w", err)
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("the backup folder cannot be read: %w", err)
	}
	tooLarge := fmt.Errorf("the account records in %s total more than %d bytes, the most pluxy takes in one request: check that this is a copy of the home's credentials folder", dir, respond.MaxBody)
	var out []json.RawMessage
	left := int64(respond.MaxBody)
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.EqualFold(filepath.Ext(e.Name()), ".json") {
			continue
		}
		b, err := readBackupFile(root, e.Name(), left)
		if errors.Is(err, bounded.ErrTooLarge) {
			return nil, tooLarge
		}
		if err != nil {
			return nil, err
		}
		if b == nil {
			continue
		}
		left -= int64(len(b))
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(b, &obj); err != nil {
			return nil, fmt.Errorf("%s is not an account record: %v", e.Name(), err)
		}
		out = append(out, json.RawMessage(b))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no account records (.json files) in %s", dir)
	}
	body, err := json.Marshal(management.TakeOverRequest{Accounts: out})
	if err != nil {
		return nil, err
	}
	if len(body) > respond.MaxBody {
		return nil, tooLarge
	}
	return out, nil
}

func readBackupFile(root *os.Root, name string, most int64) ([]byte, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return nil, fmt.Errorf("%s changed while it was read: run the command again", name)
	}
	return bounded.ReadAll(f, most)
}

func osName(os string) string {
	switch os {
	case "linux":
		return "Linux"
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "freebsd":
		return "FreeBSD"
	}
	return os
}
