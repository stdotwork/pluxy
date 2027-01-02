package main

import (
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
	"regexp"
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

var deviceArg = regexp.MustCompile(`^\w[\w.-]*$`)

func init() {
	commands = append(commands, deviceCommands()...)
	commandExamples["device list"] = []example{{"pluxy device list", "the linked devices, online or not, the link requests waiting and the join codes still good"}}
	commandExamples["device add"] = []example{
		{"pluxy device add", "link one computer in the next 10 minutes"},
		{"pluxy device add --computers 30 --for 12h", "link 30 computers in the next 12 hours"},
		{"pluxy device add --accounts work-claude", "link one computer with only this account"},
	}
	commandExamples["device code revoke"] = []example{{"pluxy device code revoke 3f9a1c07", "end the join code with this ID"}}
	commandExamples["device close"] = []example{{"pluxy device close", "stop taking link requests and end every join code before the time is up"}}
	commandExamples["device approve"] = []example{
		{"pluxy device approve amber-otter-maple", "link the device that shows this match phrase"},
		{"pluxy device approve amber-otter-maple --group work", "review the group's accounts and tool keys before linking"},
		{"pluxy device approve amber-otter-maple --accounts work-claude", "link it with only this account"},
	}
	commandExamples["device decline"] = []example{{"pluxy device decline amber-otter-maple", "turn the request with this match phrase down"}}
	commandExamples["device show"] = []example{{"pluxy device show laptop", "the accounts and packages of the device named laptop, and their state"}}
	commandExamples["device rename"] = []example{{"pluxy device rename laptop studio", "call the device named laptop studio, here and on the device"}}
	commandExamples["device remove"] = []example{{"pluxy device remove laptop", "unlink the device named laptop"}}
	commandExamples["link"] = []example{
		{"pluxy link", "look for homes on the machines your networks see, such as your tailnet, and offer to link to one"},
		{"pluxy link http://192.168.1.20:7589", "ask the pluxy at that address to be this computer's home, and wait for the answer; on a computer linked already, the address its home moved to"},
		{"pluxy link pxj_...", "link with the join code pluxy device add printed on your home"},
		{"pluxy link server-x --no-wait --json", "ask the pluxy at server-x port 7589, print the request as JSON and stop"},
	}
	commandExamples["device accounts"] = []example{{"pluxy device accounts laptop work-claude,work-codex", "lend the laptop only these two accounts"}}
	commandExamples["link switch"] = []example{{"pluxy link switch -", "paste the join code or the pluxy link command your new home printed, then confirm"}}
	commandExamples["link status"] = []example{{"pluxy link status", "your home this pluxy is linked to, and whether it is online"}}
	commandExamples["link providers"] = []example{{"pluxy link providers", "install the providers your home's accounts need and this device lacks"}}
	commandExamples["link updates"] = []example{{"pluxy link updates allow", "let this home ask for signed pluxy updates on this computer"}, {"pluxy link updates deny", "keep updates under local control"}}
	commandExamples["device group"] = []example{{"pluxy device group work laptop,office work-claude", "let just the laptop and office computers use the work group's account"}}
	commandExamples["device update"] = []example{{"pluxy device update nas", "ask nas to install the latest signed release"}}
	commandExamples["device providers"] = []example{{"pluxy device providers nas", "ask the device named nas to install the providers it lacks"}}
	commandExamples["unlink"] = []example{{"pluxy unlink", "unlink from your home, or withdraw a request still waiting"}}
	commandExamples["home keep"] = []example{{"pluxy home keep", "resume sign-in renewals here after checking that no other computer has taken over"}}
	commandExamples["home move"] = []example{{"pluxy home move pxj_...", "move to the new home. To include two other computers, first run pluxy device add --computers 3 on the new home"}}
	commandExamples["home take-over"] = []example{{"pluxy home take-over ./backup/credentials", "make this pluxy your home: unlink from the old one and take the sign-ins in its credentials folder copy"}}
	for _, words := range []string{"device approve", "device decline", "device show", "device rename", "device remove", "device accounts", "device providers", "device update"} {
		listingSteps[words] = listingStep{status: http.StatusNotFound, next: "pluxy device list shows the devices and the link requests"}
	}
}

func (o *opts) setDeviceAccounts(v string) error {
	for id := range strings.SplitSeq(v, ",") {
		if strings.TrimSpace(id) == "" {
			return errors.New("name all, none or account IDs")
		}
	}
	o.deviceAccounts = v
	return nil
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
				fs.Func("accounts", "the accounts a computer that joins with the code gets: all, none or IDs (id,id); with all (the default), one linked before keeps the choice made for it", o.setDeviceAccounts)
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
				fs.Func("group", "review and join an existing computer group by name, using its accounts and tool keys", func(v string) error {
					if strings.TrimSpace(v) == "" {
						return errors.New("give a group name")
					}
					o.approveGroup = v
					return nil
				})
				fs.BoolVar(&o.yes, "yes", false, "with --group, accept the group's current choices without asking")
				fs.Func("accounts", "the accounts it gets: all, none or IDs (id,id) (default: all, or what it got before)", o.setDeviceAccounts)
			},
			run: func(x *invocation) error { return runAnswer(x, "approve") }},
		{words: "device decline", aliases: []string{"devices decline"}, args: []string{"match"}, routes: []string{"GET /devices", "POST /devices/requests/{id}/decline"},
			summary: "decline a link request, named by its match phrase (or the device's name or the request ID)",
			run:     func(x *invocation) error { return runAnswer(x, "decline") }},
		{words: "device show", aliases: []string{"devices show"}, args: []string{"device"}, routes: []string{"GET /devices"},
			summary: "a linked device, named by its name or ID: its own accounts and packages and their state, as it last reported them",
			run:     runDeviceShow},
		{words: "device accounts", aliases: []string{"devices accounts"}, args: []string{"device", "all|none|ids"}, routes: []string{"GET /devices", "PATCH /devices/{id}"},
			summary: "choose accounts for one computer and take it out of its group (it keeps its tool key choices). Use all to include future accounts, none to share no accounts, or a comma-separated list of account IDs. The computer removes accounts it loses.",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.BoolVar(&o.yes, "yes", false, "leave the group without asking")
			},
			run: runDeviceAccounts},
		{words: "device rename", aliases: []string{"devices rename"}, args: []string{"device", "name"}, routes: []string{"GET /devices", "PATCH /devices/{id}"},
			summary: "give a linked device, named by its name or ID, another name; no two computers of a home have the same one",
			run:     runDeviceRename},
		{words: "device group", aliases: []string{"devices group"}, args: []string{"name", "devices", "all|none|ids"}, routes: []string{"GET /devices", "PUT /devices/group"},
			summary: "replace the computers in a group (comma-separated names or IDs, or - to dissolve it) and choose the accounts they may use",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.groupKeys, "tool-keys", "", "client keys from this home to accept: all, none or comma-separated key IDs (default: keep the group’s choice)")
			}, run: runDeviceGroup},
		{words: "device update", aliases: []string{"devices update"}, args: []string{"device"}, routes: []string{"GET /devices", "POST /devices/{id}/update"}, summary: "ask a linked computer to install the latest signed pluxy release and restart after requests finish", run: runDeviceUpdate},
		{words: "link updates", args: []string{"allow|deny"}, routes: []string{"GET /link", "PUT /link/updates"}, summary: "choose whether your current home may ask this computer to install signed pluxy releases and restart", run: runLinkUpdates},
		{words: "device providers", aliases: []string{"devices providers"}, args: []string{"device"}, routes: []string{"GET /devices", "POST /devices/{id}/providers"},
			summary: "ask a linked device, named by its name or ID, to install the providers it lacks now rather than when it next tries by itself",
			run:     runDeviceProviders},
		{words: "device remove", aliases: []string{"devices remove"}, args: []string{"device"}, routes: []string{"GET /devices", "DELETE /devices/{id}"},
			summary: "unlink a device, named by its name or ID: its link token stops working, and a device online is told at once",
			run:     runDevicesRemove},
		{words: "link", args: []string{"home"}, optional: true, routes: []string{"GET /link/homes", "POST /link", "GET /link", "DELETE /link/requests/{match}", "DELETE /link"},
			summary: "link this pluxy to your home, the pluxy at the address given (http://host:port, https://host, or host[:port] for http on port 7589), or with no address one found on the machines your networks see: prints a match phrase to approve on your home, then waits until it is answered. A join code made on your home, or - to read one from standard input, links at once. On a pluxy linked already, the new address of its home: the link stays. If a different computer took over as home, see pluxy link switch -h",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.linkName, "name", "", "the name your home shows for this computer (default: its host name)")
				fs.BoolVar(&o.noWait, "no-wait", false, "print the match phrase and stop (exit 7), leaving the request to be answered on your home; pluxy link status shows the result")
				fs.StringVar(&o.moveAccounts, "move-accounts", "", "which accounts already here go to your home: all, none or IDs (id,id), also on a pluxy linked already; without it you are asked on a terminal as you link, and elsewhere they stay here")
			},
			run: runLink},
		{words: "link switch", args: []string{"code"}, routes: []string{"GET /link", "POST /link/switch/{revision}"},
			summary: "replace a disconnected home without unlinking first. On the new home, run pluxy device add --accounts <ids> for a fresh code. Use - to read the code from standard input and keep it out of your shell history. Switching removes the old home's accounts and tool keys. Local accounts and unsent usage reports stay here",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.BoolVar(&o.yes, "yes", false, "switch without asking (required for pipes and --json)")
			},
			run: runLinkSwitch},
		{words: "link status", routes: []string{"GET /link"}, summary: "whether this pluxy is linked to a home, and its connection to it",
			run: func(x *invocation) error {
				var s management.LinkStatus
				return x.call(http.MethodGet, "/link", nil, nil, &s, func() {
					if !x.draw(func(width int) []line { return x.around(false, false).linkLines(s, width) }) {
						printLinkStatus(x, s)
					}
				})
			}},
		{words: "link providers", routes: []string{"POST /link/providers", "GET /link"},
			summary: "install the providers this device lacks and its home's accounts need; one that no key pluxy trusts has verified is shown first and needs your OK",
			flags: func(fs *flag.FlagSet, o *opts) {
				consentFlags(fs, o, "allow unverified providers after showing what each asks for")
			},
			run: runLinkProviders},
		{words: "home keep", routes: []string{"POST /home/keep"}, summary: "confirm this is still your only home and resume sign-in renewals here. Run only if no other computer has taken over",
			run: func(x *invocation) error {
				return x.call(http.MethodPost, "/home/keep", nil, nil, nil, func() { x.printf("this computer is still your home. Sign-in renewals resumed.\n") })
			}},
		{words: "home move", args: []string{"code"}, routes: []string{"POST /home/move"},
			summary: "move your home to the computer that made the join code. This computer counts as one use. Reconnect your other computers after the move",
			run:     runHomeMove},
		{words: "home take-over", args: []string{"backup"}, routes: []string{"POST /home/take-over"},
			summary: "make this pluxy your home after its old home is gone for good: unlink from your old home, and take the sign-ins in the backup folder (a copy of your old home's credentials folder) as this pluxy's own. Make a fresh code here for each other computer with pluxy device add --accounts <ids>. On computers still linked to the old home, run pluxy link switch -",
			run:     runHomeTakeOver},
		{words: "unlink", routes: []string{"DELETE /link"}, summary: "unlink this pluxy from its home, or withdraw a link request still waiting; your home is told when it can be reached",
			run: func(x *invocation) error {
				var r management.UnlinkReply
				return x.call(http.MethodDelete, "/link", nil, nil, &r, func() {
					if r.Ended == nil || r.Ended.Home == nil {
						x.printf("this pluxy is not linked to a home\n")
						return
					}
					x.printf("unlinked from %s\n", x.cell(r.Ended.Home.Name))
					if !r.HomeTold {
						x.eprintf("your home could not be reached, so it still lists this computer: remove it there with pluxy device remove %s\n", x.errCell(r.Name))
					}
				})
			}},
	}
}

func runDevices(x *invocation) error {
	var r management.DevicesReply
	return x.call(http.MethodGet, "/devices", nil, nil, &r, func() {
		if r.RenewalPause != "" {
			x.printf("%s %s\n", x.cell(r.RenewalPause), management.RenewalChoices)
		}
		if x.draw(func(width int) []line { return x.around(true, false).deviceLines(r, width) }) {
			return
		}
		if r.Linking.Open && r.Linking.Until != nil {
			x.printf("link requests are taken until %s\n", r.Linking.Until.Local().Format(time.DateTime))
		}
		for _, c := range r.Codes {
			x.printf("join code %s links computers until %s, %d of %d joined: pluxy device code revoke %s ends it\n", c.ID, c.ExpiresAt.Local().Format(time.DateTime), c.Joined, c.Computers, c.ID)
			if c.LimitedTo != nil {
				x.printf("%s\n", x.gets("a computer it links", c.LimitedTo))
			}
		}
		if len(r.Devices) == 0 && len(r.Requests) == 0 {
			x.printf("no devices are linked to this pluxy; pluxy device add links one\n")
			return
		}
		if len(r.Devices) > 0 {
			joined := slices.ContainsFunc(r.Devices, func(d management.Device) bool { return d.Code != "" })
			rows := [][]string{{"NAME", "STATE", "LAST REPORT", "ROUTING", "VERSION", "OS", "LAST SEEN", "ADDRESS", "LAST HOUR", "TODAY", "MISSING PROVIDERS", "ID"}}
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
				rows = append(rows, []string{x.cell(d.Name), state, deviceReport(d).plain(), dash(reportedRouting(d).summary), dash(x.cell(d.Version)), dash(x.cell(osName(d.OS))), seen, dash(d.Address), hour, today, dash(x.cell(strings.Join(d.MissingProviders, ", "))), d.ID})
				if joined {
					rows[len(rows)-1] = append(rows[len(rows)-1], dash(d.Code))
				}
			}
			x.table(rows)
			for _, d := range r.Devices {
				if d.LimitedTo != nil {
					x.printf("home access saved here: %s\n", deviceGets(x, d))
				}
				if d.HeldBack != nil {
					x.printf("%s runs a pluxy too old for accounts and keys with limits, so it does not get %s. Update pluxy on it.\n", x.cell(d.Name), heldBackText(*d.HeldBack))
				}
			}
		}
		if len(r.Requests) > 0 {
			if len(r.Devices) > 0 {
				x.printf("\n")
			}
			x.printf("waiting for an answer (pluxy device approve <match>):\n")
			rows := [][]string{{"MATCH", "NAME", "OS", "FROM", "ASKED", "REPLACES", "ON APPROVAL"}}
			for _, q := range r.Requests {
				rows = append(rows, []string{q.Match, x.cell(q.Name), dash(x.cell(osName(q.OS))), dash(q.Address), q.AskedAt.Local().Format(time.DateTime), dash(x.cell(q.Replaces)), x.cell(approvalAccounts(q))})
			}
			x.table(rows)
			if hint := approvalGroupHint(r); hint != "" {
				x.printf("%s\n", x.cell(hint))
			}
		}
		if len(r.Accounts) > 0 && len(r.Devices) > 0 {
			x.printf("\naccounts at home:\n")
			rows := [][]string{{"ACCOUNT", "CAN SHARE", "WHY NOT"}}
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
	ask := management.MakeJoinCodeRequest{Computers: o.computers, Seconds: seconds, Address: o.linkAddress}
	if o.deviceAccounts != "" {
		ask.LimitedTo = chosenLimit(o.deviceAccounts).LimitedTo
	}
	var made management.JoinCodeReply
	_, err := x.client.Call(x.ctx, http.MethodPost, "/devices/codes", nil, ask, &made)
	if err == nil && ask.LimitedTo != nil && made.Code.LimitedTo == nil {
		_, _ = x.client.Call(x.ctx, http.MethodDelete, management.JoinCodePath(made.Code.ID), nil, nil, nil)
		return x.chosenCodeUnsupported()
	}
	var refused *management.APIError
	errors.As(err, &refused)
	older := refused != nil && (refused.Status == http.StatusNotFound || refused.Status == http.StatusMethodNotAllowed)
	if older {
		if ask.LimitedTo != nil {
			return x.chosenCodeUnsupported()
		}
		err = fmt.Errorf("the pluxy at %s is older than join codes. Update it, or link without a code: pluxy device add", x.target.url)
	}
	switch {
	case err == nil:
		added.JoinCodeReply = &made
	case added.LinkingReply == nil || o.linkAddress != "" || ask.LimitedTo != nil || refused == nil:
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
		if c.Code.LimitedTo != nil {
			x.printf("%s\n", x.gets("a computer it links", c.Code.LimitedTo))
		}
	}
	if added.LinkingReply != nil {
		if added.JoinCodeReply != nil {
			x.printf("\nwithout the code, a device asks and you approve it:\n")
		}
		printLinking(x, *added.LinkingReply)
	}
	return nil
}

func (x *invocation) chosenCodeUnsupported() error {
	return fmt.Errorf("the pluxy at %s is older than join codes for chosen accounts. Update it before linking this computer", x.target.url)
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
	approve := "pluxy device approve <match>"
	if x.opts.deviceAccounts != "" {
		approve += " --accounts " + x.opts.deviceAccounts
	}
	x.printf("then approve the match phrase it shows: %s\n", approve)
}

func addressKindName(kind string) string {
	switch kind {
	case management.AddressTailnet:
		return "tailnet"
	case management.AddressHome:
		return "local network"
	}
	return "other network"
}

func noAddressWarning(why string, note *management.NetworkProblem) string {
	switch why {
	case management.WhyLoopback:
		return "this pluxy listens only on this computer, so no other computer can reach it, and no device can link"
	case management.WhyNeedsHTTPS:
		if note != nil {
			return "this pluxy's addresses are on no local network, so a device links to them over plain http only through a network that encrypts them. " + note.Message
		}
		return "this pluxy's addresses are on no local network or tailnet, and a device links to those over plain http only when they are: serve https (Settings, Network, Use HTTPS in the panel) so the addresses are https ones"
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
	const placeholder = "<this computer's address>"
	u, err := url.Parse(core)
	if err != nil || u.Host == "" {
		return placeholder
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); thismachine.IsLoopback(host) || err == nil && ip.IsUnspecified() {
		hint := u.Scheme + "://" + placeholder
		if port := u.Port(); port != "" {
			hint += ":" + port
		}
		return hint
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}

func runAnswer(x *invocation, verb string) error {
	if x.opts.approveGroup != "" && x.opts.deviceAccounts != "" {
		return usageError{"choose either --accounts or --group"}
	}
	if x.opts.yes && x.opts.approveGroup == "" {
		return usageError{"--yes needs --group"}
	}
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
	if x.opts.approveGroup != "" {
		revision, err := x.approvalGroup(r, q)
		if err != nil || revision == "" {
			return err
		}
		body = map[string]string{"group_revision": revision}
	} else if x.opts.deviceAccounts != "" {
		if q.DeviceLimit == nil {
			return fmt.Errorf("the pluxy at %s does not confirm it can apply your account choice, so nothing was approved. Update it and try again", x.target.url)
		}
		body = chosenLimit(x.opts.deviceAccounts)
	}
	var d management.DeviceReply
	return x.call(http.MethodPost, management.LinkRequestPath(q.ID, verb), nil, body, &d, func() {
		x.printf("%s is linked to this pluxy (match %s)\n", x.cell(d.Device.Name), d.Device.Match)
		if q.Replaces != "" {
			x.printf("it took the place of %s, which is unlinked\n", x.cell(q.Replaces))
		}
		x.printf("%s\n", deviceGets(x, d.Device))
		if d.Device.Group != "" {
			x.printf("group: %s\ntool keys from home: %s\n", x.cell(d.Device.Group), x.cell(approvalAccess(d.Device.ClientKeyIDs)))
		} else if q.DeviceLimit != nil {
			arg := d.Device.ID
			if deviceArg.MatchString(d.Device.Name) {
				arg = d.Device.Name
			}
			x.printf("to change its accounts, run pluxy device accounts %s <all|none|ids>\n", x.cell(arg))
		}
	})
}

func heldBackText(h management.DeviceHeldBack) string {
	counted := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	var held []string
	if h.Accounts > 0 {
		held = append(held, counted(h.Accounts, "account", "accounts"))
	}
	if h.Keys > 0 {
		held = append(held, counted(h.Keys, "key", "keys"))
	}
	return strings.Join(held, " and ")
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
		if !d.Device.Online {
			x.printf("It was offline and may keep using shared accounts until it contacts this home.\n")
		}
		if d.CodeEnded != "" {
			x.printf("the join code it linked with (%s) still worked, so it is revoked: make another for your other computers with pluxy device add\n", d.CodeEnded)
		}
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

func deviceChoice(ids *[]string, kind string) string {
	if ids == nil {
		return "all, including future " + kind
	}
	if len(*ids) == 0 {
		return "none"
	}
	return "only " + strings.Join(*ids, ", ")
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
	change := management.DeviceAccess{DeviceLimit: chosenLimit(x.args[1]), AccessRevision: found.AccessRevision}
	if found.Group != "" && x.prompts() && !x.opts.yes {
		x.eprintf("%s will leave the group %s.\n", x.errCell(found.Name), x.errCell(found.Group))
		x.eprintf("Accounts now: %s\n", x.errCell(deviceChoice(found.LimitedTo, "accounts")))
		x.eprintf("Accounts after saving: %s\n", x.errCell(deviceChoice(change.LimitedTo, "accounts")))
		x.eprintf("Home tool keys (unchanged): %s\n", x.errCell(deviceChoice(found.ClientKeyIDs, "keys")))
		if !confirm(x.stdin, x.stderr, "Leave the group and save? [y/N]: ") {
			x.eprintf("Nothing changed.\n")
			return nil
		}
	}
	return x.call(http.MethodPatch, management.DevicePath(found.ID), nil, change, &d, func() {
		if found.Group != "" {
			x.printf("%s left the group %s\n", x.cell(d.Device.Name), x.cell(found.Group))
		}
		x.printf("Home tool keys (unchanged): %s\n", x.cell(deviceChoice(d.Device.ClientKeyIDs, "keys")))
		if d.Device.LimitedTo == nil {
			x.printf("%s, including future accounts\n", deviceGets(x, d.Device))
			return
		}
		x.printf("%s\n", deviceGets(x, d.Device))
		x.printf("New accounts stay off until you choose them.\n")
		if !d.Device.Online {
			x.printf("it is offline now, so an account it had stays there until it connects again\n")
		}
		printKeysLeft(x, d.Keys)
	})
}

func runDeviceRename(x *invocation) error {
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil {
		return err
	}
	found, err := findDevice(r, x.args[0])
	if err != nil {
		return err
	}
	var d management.DeviceReply
	return x.call(http.MethodPatch, management.DevicePath(found.ID), nil, map[string]string{"name": x.args[1]}, &d, func() {
		x.printf("%s is now named %s\n", x.cell(found.Name), x.cell(d.Device.Name))
	})
}

func deviceGets(x *invocation, d management.Device) string {
	return x.gets(x.cell(d.Name), d.LimitedTo)
}

func (x *invocation) gets(who string, accounts *[]string) string {
	return who + " " + x.cell(accountAccess(accounts))
}

func accountAccess(accounts *[]string) string {
	switch {
	case accounts == nil:
		return "gets every account this pluxy lends"
	case len(*accounts) == 0:
		return "gets no accounts"
	}
	return "gets only " + joinNames(*accounts)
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
	if x.draw(func(width int) []line { return x.around(true, false).deviceDetail(d, width) }) {
		return nil
	}
	state := "offline"
	if d.Online {
		state = "online"
	}
	x.printf("%s (%s), %s, pluxy %s on %s\n", x.cell(d.Name), d.ID, state, dash(x.cell(d.Version)), dash(x.cell(osName(d.OS))))
	if d.Group != "" {
		x.printf("group: %s\n", x.cell(d.Group))
	}
	printDeviceKeys(x, d)
	printUpdateStatus(x, d.Update, d.Version)
	x.printf("home access saved here: %s\n", deviceGets(x, d))
	if d.Code != "" {
		x.printf("it joined with join code %s at %s\n", d.Code, d.LinkedAt.Local().Format(time.DateTime))
	}
	if len(d.Providers) > 0 {
		x.printf("\n")
		printProviders(x, d.Providers)
		x.printf("\n")
	}
	s := d.Status
	if s == nil {
		x.printf("it has not reported its accounts and packages since this pluxy started: a device reports them each time it connects, unless its pluxy is older than this one\n")
		return nil
	}
	x.printf("last report: %s\n", reportTime(d))
	if r := reportedRouting(d); r.detail != "" {
		x.printf("%s\n", r.detail)
	}
	for _, tool := range s.Tools {
		x.printf("%s: %s\n", x.cell(tool.Name), x.cell(tool.State))
	}
	if len(s.Accounts) == 0 && s.MoreAccounts == 0 {
		x.printf("\nno accounts\n")
	} else {
		x.printf("\n")
		rows := [][]string{{"ACCOUNT", "NAME", "PROVIDER", "FROM", "STATE", "WHY"}}
		for _, a := range s.Accounts {
			st := a.State
			if a.Disabled {
				st += " (turned off)"
			} else if a.QuotaOnly != nil && *a.QuotaOnly {
				st += " (quota only)"
			}
			from := "this device"
			if a.Source == "home" {
				from = "your home"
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
		if x.opts.moveAccounts != "" {
			return usageError{"--move-accounts needs your home's address or a join code: without a terminal to ask on, pluxy link alone only lists the homes it finds"}
		}
		return listHomes(x)
	}
	address, err := chooseHome(x, x.asker())
	if err != nil || address == "" {
		return err
	}
	return linkTo(x, address)
}

func lineAsker(x *invocation) func(string) (string, error) {
	return func(prompt string) (string, error) {
		x.eprintf("%s", prompt)
		r, err := x.lines().next(x.ctx)
		switch {
		case err != nil:
			x.eprintf("\n")
			return "", errors.New("stopped, so nothing was linked")
		case r.tooLong:
			return "", errors.New("the answer is too long, so nothing was linked")
		case !r.ok:
			x.eprintf("\n")
			return "", errors.New("standard input ended, so nothing was linked")
		}
		return strings.TrimSpace(r.text), nil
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
	if x.prompts() {
		x.eprintf("join code: ")
	}
	r, err := x.lines().next(x.ctx)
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
		return x.olderCoreLinked(err)
	}
	if s.State == management.LinkLinked && !strings.HasPrefix(strings.TrimSpace(address), management.JoinCodePrefix) {
		if !x.json {
			x.printf("still linked to your home, %s, which this pluxy now knows at %s\n", x.cell(s.Home.Name), address)
		}
		if x.opts.moveAccounts == "" {
			return x.showLink(body)
		}
		return x.settleAccounts(s, body)
	}
	if s.State == management.LinkWaiting {
		home := "your home"
		if s.Home != nil {
			home = fmt.Sprintf("%s (%s)", x.errCell(s.Home.Name), s.Home.Address)
		}
		x.eprintf("asked %s to link this pluxy\n", home)
		x.eprintf("match phrase: %s\n", s.Match)
		x.eprintf("on your home, check that it shows the same phrase, then run: pluxy device approve %s\n", s.Match)
		if x.opts.noWait {
			if x.json {
				if err := x.writeBody(body); err != nil {
					return err
				}
			}
			return waitingError{"waiting for your home to answer the link request: pluxy link status shows the result"}
		}
	}
	if s.State == management.LinkWaiting {
		if s, body, err = x.untilAnswered(s); err != nil {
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
	if !x.json {
		x.printf("linked to your home, %s\n", x.cell(s.Home.Name))
	}
	return x.settleAccounts(s, body)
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
		x.printf("  %s\n", x.cell(approvalEffect(r)))
	}
}

func linkHealthFacts(s management.LinkStatus, when func(time.Time) string) [][2]string {
	usage := "pending count unknown"
	if n := s.UsagePending; n != nil {
		usage = plural(int64(*n), "record") + " awaiting home confirmation"
	}
	routing := "unknown"
	if r := s.RoutingSync; r != nil {
		switch r.State {
		case management.RoutingApplying:
			routing = "applying here"
		case management.RoutingApplied:
			routing = "applied here"
			if r.LastAppliedAt == nil {
				routing = "confirmed here"
			}
		case management.RoutingRejected:
			routing = "rejected here"
		case management.RoutingIncompatible:
			routing = "unsupported format"
		case management.RoutingFailed:
			routing = "failed to apply here"
		}
	}
	facts := [][2]string{{"Usage here", usage}, {"Home routing", routing}}
	if r := s.RoutingSync; r != nil && r.LastAppliedAt != nil {
		facts = append(facts, [2]string{"Last applied here", when(*r.LastAppliedAt)})
	}
	return facts
}

func afterHomeUnlink() []string {
	return []string{
		"Your local accounts, keys and request history stay here.",
		"In your tools, replace any keys from that home.",
		"Run pluxy account list to see what you can use here.",
		"To link again, run pluxy device add on the home you want.",
		"Here, run pluxy link - and paste just the new join code.",
	}
}

func printLinkStatus(x *invocation, s management.LinkStatus) {
	switch s.State {
	case management.LinkLinked:
		x.printf("linked to your home, %s (%s)\n", x.cell(s.Home.Name), s.Home.Address)
		printUpdateStatus(x, s.Update, "")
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
			if s.SwitchWithCode && s.SwitchRevision != "" {
				x.printf("if another computer took over, run: pluxy link switch -\n")
			}
		}
		for _, f := range linkHealthFacts(s, func(t time.Time) string { return t.Local().Format(time.DateTime) }) {
			x.printf("%s: %s\n", strings.ToLower(f[0]), f[1])
		}
		if len(s.Providers) > 0 {
			printProviders(x, s.Providers)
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
		if a := s.Attempt; a != nil && a.EndedAt == nil {
			with := "to the address you gave"
			switch {
			case a.JoinCode:
				with = "with a join code"
			case a.Address != "":
				with = "to " + x.cell(a.Address)
			}
			x.printf("linking %s now, since %s: your home has not answered yet\n", with, a.StartedAt.Local().Format(time.DateTime))
			x.printf("this cannot be cancelled until your home answers or pluxy stops waiting for it; run pluxy link status again for the result\n")
			break
		}
		x.printf("not linked to a home\n")
		if a := s.Attempt; a != nil {
			x.printf("the last try to link failed at %s: %s\n", a.EndedAt.Local().Format(time.DateTime), x.cell(a.Error))
		}
		if e := s.Ended; e != nil {
			home := "your home"
			if e.Home != nil && e.Home.Name != "" {
				home = x.cell(e.Home.Name)
			}
			switch e.Why {
			case management.EndedUnlinkedByHome:
				if e.MovedTo != "" {
					to := x.cell(e.MovedTo)
					x.printf("your home moved from %s to %s at %s\n", home, to, e.At.Local().Format(time.DateTime))
					x.printf("run pluxy device add on %s, then run the pluxy link command here\n", to)
					x.printf("replace tool keys from your old home. Keys made here still work\n")
					break
				}
				x.printf("unlinked by home %s at %s\n", home, e.At.Local().Format(time.DateTime))
				for _, step := range afterHomeUnlink() {
					x.printf("%s\n", step)
				}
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
		line += " (local network)"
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

func runHomeMove(x *invocation) error {
	var r management.MoveHomeReply
	return x.call(http.MethodPost, "/home/move", nil, management.MoveHomeRequest{Join: x.args[0]}, &r, func() {
		x.printf("your home is %s now, and this pluxy is linked to it\n", x.cell(r.Home.Name))
		if !r.SignInsTravel {
			x.printf("this pluxy reaches it only without encryption, so its sign-ins stay here: sign in on your new home, or link through Tailscale and run pluxy link --move-accounts all\n")
		} else if len(r.SignIns) > 0 {
			x.printf("sign-ins on their way to it: %s; pluxy link status shows any that stay\n", strings.Join(r.SignIns, ", "))
		}
		if len(r.Unlinked) > 0 {
			x.printf("reconnect %s (%s)\n", countOf(len(r.Unlinked), "computer", "computers"), x.cell(strings.Join(r.Unlinked, ", ")))
			x.printf("check pluxy account list on your new home. For each computer, run pluxy device add there and run the printed pluxy link command on that computer\n")
			x.printf("use --accounts to limit access. A code for several computers also works if it has uses left\n")
			x.printf("on those computers, replace tool keys from this home. Keys still work where you made them\n")
		}
	})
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
				x.printf("the old home paused sign-in renewals\n")
			} else {
				x.printf("the old home did not answer. After you confirm this home, pluxy will keep trying to tell the old one to stop renewing. Update pluxy there before starting it\n")
			}
		}
		if r.RenewalPause != "" {
			x.printf("%s %s\n", x.cell(r.RenewalPause), management.RenewalChoices)
		}
		x.printf("this pluxy is now a home, with %d sign-ins: %s\n", len(r.Accounts), strings.Join(r.Accounts, ", "))
		if len(r.MovesCancelled) > 0 {
			x.printf("moves to your old home cancelled, as the backup has no working copy from them: %s; this pluxy keeps and refreshes them\n", strings.Join(r.MovesCancelled, ", "))
		}
		x.printf("Check pluxy account list here. For each other computer, make a fresh code with pluxy device add --accounts <ids>, choosing only the accounts it needs.\n")
		x.printf("On that computer, run pluxy link status. If the old home is offline, run pluxy link switch - and paste the code or the printed pluxy link command. If already unlinked, use pluxy link - with just the code.\n")
		x.printf("If switching is unavailable, update pluxy on that computer first.\n")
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
	tooLarge := fmt.Errorf("the account records in %s total more than %d bytes, the most pluxy takes in one request: check that this is a copy of your home's credentials folder", dir, respond.MaxBody)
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
