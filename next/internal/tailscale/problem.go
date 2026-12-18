package tailscale

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"

	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	DownloadPage = "https://tailscale.com/download"
	DNSSettings  = "https://login.tailscale.com/admin/dns"
	MachinesPage = "https://login.tailscale.com/admin/machines"
	saidLimit    = 300
	wrapperPeek  = 1024
)

type Problem = management.NetworkProblem

var currentUser = func() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "$USER"
}

type setup int

const (
	withApp setup = iota
	withLinuxService
	withHomebrew
	withMacDaemon
)

var goos = runtime.GOOS

func setupOf(program string) setup {
	switch goos {
	case "linux":
		return withLinuxService
	case "darwin":
		return macSetup(program)
	}
	return withApp
}

func macSetup(program string) setup {
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil || inAppBundle(resolved) || appWrapper(resolved) {
		return withApp
	}
	if strings.Contains(filepath.ToSlash(resolved), "/Cellar/tailscale/") {
		return withHomebrew
	}
	return withMacDaemon
}

func inAppBundle(path string) bool { return strings.Contains(filepath.ToSlash(path), ".app/Contents/") }

func appWrapper(path string) bool {
	f, err := private.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	head := make([]byte, wrapperPeek)
	n, _ := io.ReadFull(f, head)
	return bytes.HasPrefix(head[:n], []byte("#!")) && bytes.Contains(head[:n], []byte("Tailscale.app"))
}

func (s setup) usesCommands() bool { return s != withApp }

const lookAtTailscale = "run tailscale status on this computer to see what Tailscale says"

func notInstalled(err error) *Problem {
	p := &Problem{Code: management.TailscaleProblemNotInstalled,
		Message: "Tailscale is not installed on this computer, or pluxy cannot find its tailscale program.",
		Fix:     "install Tailscale (" + DownloadPage + "), or set " + Env + " to the full path of its tailscale program"}
	var nf *notFoundError
	if errors.As(err, &nf) && nf.named != "" {
		p.Message = nf.Error() + "."
		p.Fix = "set " + Env + " to the full path of Tailscale's tailscale program, or leave it unset to look on PATH"
	}
	return p
}

func notRunning(program string) *Problem {
	p := &Problem{Code: management.TailscaleProblemNotRunning, Message: "Tailscale is installed, but its service is not running."}
	switch setupOf(program) {
	case withLinuxService:
		p.Fix = "sudo systemctl enable --now tailscaled"
	case withHomebrew:
		p.Fix = "sudo brew services start tailscale"
	case withMacDaemon:
		p.Fix = "sudo tailscaled install-system-daemon"
	default:
		p.Fix = "open the Tailscale app"
	}
	return p
}

func noAccess() *Problem {
	return &Problem{Code: management.TailscaleProblemNoAccess,
		Message: fmt.Sprintf("Tailscale runs, but the user pluxy runs as (%s) may not read it.", currentUser()),
		Fix:     "run pluxy as a user that can open tailscaled's socket; in containers, share the socket's folder and run both as the same user"}
}

func needsOperator(program string) *Problem {
	p := &Problem{Code: management.TailscaleProblemNeedsOperator,
		Message: fmt.Sprintf("Tailscale on this computer lets only an administrator change what it shares, and pluxy runs as %s.", currentUser())}
	if setupOf(program).usesCommands() {
		p.Fix = "sudo tailscale set --operator=" + currentUser()
	} else {
		p.Fix = "run pluxy as an administrator of this computer"
	}
	return p
}

func devicesAtLoopback() Problem {
	return Problem{Code: management.TailscaleProblemDevicesAtLoopback,
		Message: "pluxy cannot tell the devices that come through the share apart, so their wrong keys share one count; the home lists them at 127.0.0.1, as it does wherever Tailscale runs."}
}

func handsOverTo(listen string, tls, dualStack bool) bool {
	target, p := Target(listen, tls, dualStack)
	return p == nil && strings.Contains(target, "://127.0.0.1:")
}

func handedOverListen(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || host != "127.0.0.1" {
		return listen
	}
	return net.JoinHostPort("0.0.0.0", port)
}

func userspaceNetworking(listen string, handedOver bool) Problem {
	const own = "this computer's own connections to tailnet addresses do not go through Tailscale, so they never reach the tailnet from here, and pluxy sends no plain http to them"
	const fix = "to link to a home on the tailnet from this computer, run Tailscale with its own network interface; or give an address of the home this computer reaches without Tailscale, such as an https:// one"
	if handedOver {
		return Problem{Code: management.TailscaleProblemUserspace,
			Message: "Tailscale here runs in userspace networking: " + own + ". Other machines on the tailnet still reach core at this computer's tailnet addresses, because tailscaled passes their connections on to core at 127.0.0.1.",
			Fix:     fix}
	}
	port := "7589"
	if _, p, err := net.SplitHostPort(listen); err == nil && p != "" && p != "0" {
		port = p
	}
	return Problem{Code: management.TailscaleProblemUserspace,
		Message: "Tailscale here runs in userspace networking: it passes the tailnet's connections on only to 127.0.0.1, and core listens on " + listen + ", so no tailnet address reaches core. Also, " + own + ".",
		Fix:     "make core listen on 127.0.0.1 or on every address (pluxy settings set listen=0.0.0.0:" + port + "); to link to a home on the tailnet from this computer, run Tailscale with its own network interface"}
}

func noAnswer(limitSeconds int, program string) *Problem {
	if goos == "darwin" && program != "" && setupOf(program) == withApp && extensionDisabled(systemExtensions()) {
		return blockedOnVPNPrompt(limitSeconds)
	}
	return &Problem{Code: management.TailscaleProblemNoAnswer,
		Message: fmt.Sprintf("Tailscale did not answer within %d seconds.", limitSeconds),
		Fix:     "check that tailscale status answers on this computer, then try again"}
}

const turnOnExtension = "in System Settings, open General, Login Items & Extensions, scroll to Network Extensions, click the ⓘ icon and turn on Tailscale Network Extension, then choose Allow if macOS asks to add a VPN configuration (on macOS 14 and earlier the steps are under Privacy & Security: " + SystemExtensionPage + ")"

func extensionNotStarted(said string) *Problem {
	return &Problem{Code: management.TailscaleProblemNotRunning,
		Message: "Tailscale is installed, but its network extension is not running: the Tailscale app said " + strconv.Quote(said),
		Fix:     turnOnExtension}
}

func blockedOnVPNPrompt(limitSeconds int) *Problem {
	return &Problem{Code: management.TailscaleProblemNoAnswer,
		Message: fmt.Sprintf("Tailscale did not answer within %d seconds: its network extension is turned off, so the Tailscale app waits on a macOS prompt, \"Tailscale\" Would Like to Add VPN Configurations.", limitSeconds),
		Fix:     turnOnExtension}
}

func appFailedToStart(r ran) string {
	head := r.stdout[:min(len(r.stdout), saidLimit*4)]
	line := firstLine(string(head))
	if strings.HasPrefix(strings.ToLower(line), "the tailscale cli failed to start") {
		return line
	}
	return ""
}

func failed(said string) *Problem {
	p := &Problem{Code: management.TailscaleProblemFailed, Message: "Tailscale refused.", Fix: lookAtTailscale}
	if line := firstLine(said); line != "" {
		p.Message = "Tailscale refused: " + line
	}
	return p
}

func unreadable(what string) *Problem {
	return &Problem{Code: management.TailscaleProblemFailed, Message: "Tailscale's answer to " + what + " is not in a form pluxy reads.", Fix: lookAtTailscale}
}

func tooLarge(what string) *Problem {
	return &Problem{Code: management.TailscaleProblemFailed,
		Message: fmt.Sprintf("Tailscale's answer to %s is larger than the %d MiB pluxy reads.", what, stdoutCap>>20),
		Fix:     lookAtTailscale}
}

func magicDNSOff() *Problem {
	return &Problem{Code: management.TailscaleProblemMagicDNSOff,
		Message: "MagicDNS is off on this tailnet, so other machines cannot reach what this one shares by its name.",
		Fix:     "turn on MagicDNS in the tailnet's DNS settings (" + DNSSettings + ")"}
}

func httpsOff() Problem {
	return Problem{Code: management.TailscaleProblemHTTPSOff,
		Message: "HTTPS certificates are off on this tailnet, so pluxy shares over plain http (WireGuard still encrypts it between machines).",
		Fix:     "to share over https, turn on HTTPS certificates in the tailnet's DNS settings (" + DNSSettings + ")"}
}

func byState(state, loginURL, program string) *Problem {
	switch state {
	case management.TailscaleNotRunning:
		return notRunning(program)
	case management.TailscaleLoggedOut:
		p := &Problem{Code: management.TailscaleProblemLoggedOut, Message: "Tailscale is not signed in on this computer."}
		switch {
		case loginURL != "":
			p.Fix = "sign in at " + loginURL
		case setupOf(program).usesCommands():
			p.Fix = "sudo tailscale up"
		default:
			p.Fix = "sign in from the Tailscale app"
		}
		return p
	case management.TailscaleNeedsApproval:
		return &Problem{Code: management.TailscaleProblemNeedsApproval,
			Message: "This computer waits for the tailnet's admin to approve it.",
			Fix:     "approve it in the tailnet's admin console (" + MachinesPage + ")"}
	case management.TailscaleStopped:
		p := &Problem{Code: management.TailscaleProblemStopped, Message: "Tailscale is turned off on this computer."}
		if setupOf(program).usesCommands() {
			p.Fix = "sudo tailscale up"
		} else {
			p.Fix = "turn Tailscale on in its app"
		}
		return p
	case management.TailscaleStarting:
		return &Problem{Code: management.TailscaleProblemStarting, Message: "Tailscale is starting.", Fix: "wait a moment, then check again"}
	case management.TailscaleOtherUser:
		return &Problem{Code: management.TailscaleProblemOtherUser,
			Message: fmt.Sprintf("Tailscale on this computer is in use by another of its users, not the one pluxy runs as (%s).", currentUser()),
			Fix:     "sign that user out of the Tailscale app, then sign in to Tailscale as " + currentUser()}
	}
	return &Problem{Code: management.TailscaleProblemFailed, Message: "Tailscale is in a state pluxy does not know.", Fix: lookAtTailscale}
}

func classify(r ran, what string, limitSeconds int, program string) *Problem {
	if r.err != nil {
		var nf *notFoundError
		if errors.As(r.err, &nf) {
			return notInstalled(r.err)
		}
	}
	if r.timedOut {
		return noAnswer(limitSeconds, program)
	}
	if goos == "darwin" {
		if line := appFailedToStart(r); line != "" {
			return extensionNotStarted(line)
		}
	}
	said := strings.ToLower(r.stderr)
	switch {
	case strings.Contains(said, "access denied"), strings.Contains(said, "connect: permission denied"):
		return noAccess()
	case strings.Contains(said, "failed to connect to local tailscale"),
		strings.Contains(said, "doesn't appear to be running"),
		strings.Contains(said, "is tailscale running"),
		strings.Contains(said, "is the tailscale service running"):
		return notRunning(program)
	}
	if r.tooLarge {
		return tooLarge(what)
	}
	return failed(r.stderr)
}

var terminalEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func classifyChange(r ran, limitSeconds int, program string) *Problem {
	if !r.timedOut && strings.Contains(strings.ToLower(r.stderr), "access denied") {
		return needsOperator(program)
	}
	return classify(r, "the change", limitSeconds, program)
}

func firstLine(s string) string {
	for line := range strings.Lines(terminalEscape.ReplaceAllString(s, "")) {
		line = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, line))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(strings.ToLower(line), "warning: client version") {
			continue
		}
		if r := []rune(line); len(r) > saidLimit {
			line = string(r[:saidLimit]) + "…"
		}
		return line
	}
	return ""
}
