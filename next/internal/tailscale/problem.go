package tailscale

import (
	"errors"
	"fmt"
	"os/user"
	"runtime"
	"strings"
	"unicode"

	"github.com/stdotwork/pluxy/next/management"
)

const (
	DownloadPage = "https://tailscale.com/download"
	DNSSettings  = "https://login.tailscale.com/admin/dns"
	MachinesPage = "https://login.tailscale.com/admin/machines"
	saidLimit    = 300
)

type Problem = management.TailscaleProblem

var currentUser = func() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "$USER"
}

func onLinux() bool { return runtime.GOOS == "linux" }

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

func notRunning() *Problem {
	p := &Problem{Code: management.TailscaleProblemNotRunning, Message: "Tailscale is installed, but its service is not running."}
	if onLinux() {
		p.Fix = "sudo systemctl enable --now tailscaled"
	} else {
		p.Fix = "open the Tailscale app"
	}
	return p
}

func noAccess() *Problem {
	return &Problem{Code: management.TailscaleProblemNoAccess,
		Message: fmt.Sprintf("Tailscale runs, but the user pluxy runs as (%s) may not open its socket.", currentUser()),
		Fix:     "run pluxy as a user that can open tailscaled's socket; in containers, share the socket's folder and run both as the same user"}
}

func needsOperator() *Problem {
	p := &Problem{Code: management.TailscaleProblemNeedsOperator,
		Message: fmt.Sprintf("Tailscale on this computer lets only an administrator change what it shares, and pluxy runs as %s.", currentUser())}
	if onLinux() {
		p.Fix = "sudo tailscale set --operator=" + currentUser()
	} else {
		p.Fix = "run pluxy as an administrator of this computer"
	}
	return p
}

func noAnswer(limitSeconds int) *Problem {
	return &Problem{Code: management.TailscaleProblemNoAnswer,
		Message: fmt.Sprintf("Tailscale did not answer within %d seconds.", limitSeconds),
		Fix:     "check that tailscale status answers on this computer, then try again"}
}

func failed(said string) *Problem {
	p := &Problem{Code: management.TailscaleProblemFailed, Message: "Tailscale refused.", Fix: "run tailscale status on this computer to see what Tailscale says"}
	if line := firstLine(said); line != "" {
		p.Message = "Tailscale refused: " + line
	}
	return p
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

func byState(state, loginURL string) *Problem {
	switch state {
	case management.TailscaleNotRunning:
		return notRunning()
	case management.TailscaleLoggedOut:
		p := &Problem{Code: management.TailscaleProblemLoggedOut, Message: "Tailscale is not signed in on this computer."}
		switch {
		case loginURL != "":
			p.Fix = "sign in at " + loginURL
		case onLinux():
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
		if onLinux() {
			p.Fix = "sudo tailscale up"
		} else {
			p.Fix = "turn Tailscale on in its app"
		}
		return p
	case management.TailscaleStarting:
		return &Problem{Code: management.TailscaleProblemStarting, Message: "Tailscale is starting.", Fix: "wait a moment, then check again"}
	}
	return &Problem{Code: management.TailscaleProblemFailed, Message: "Tailscale is in a state pluxy does not know.", Fix: "run tailscale status on this computer to see what Tailscale says"}
}

func classify(r ran, limit int) *Problem {
	if r.err != nil {
		var nf *notFoundError
		if errors.As(r.err, &nf) {
			return notInstalled(r.err)
		}
	}
	if r.timedOut {
		return noAnswer(limit)
	}
	said := strings.ToLower(r.stderr)
	switch {
	case strings.Contains(said, "access denied"):
		return needsOperator()
	case strings.Contains(said, "connect: permission denied"):
		return noAccess()
	case strings.Contains(said, "failed to connect to local tailscale"),
		strings.Contains(said, "doesn't appear to be running"),
		strings.Contains(said, "is tailscale running"),
		strings.Contains(said, "is the tailscale service running"):
		return notRunning()
	}
	if r.tooLarge {
		return failed("its reply was larger than pluxy reads")
	}
	return failed(r.stderr)
}

func firstLine(s string) string {
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, line))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if r := []rune(line); len(r) > saidLimit {
			line = string(r[:saidLimit]) + "…"
		}
		return line
	}
	return ""
}
