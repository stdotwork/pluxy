package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	mgmt "github.com/stdotwork/pluxy/management"
)

const (
	headscaleImage = "headscale/headscale:v0.29.8"
	tailscaleImage = "tailscale/tailscale:v1.104.7"
	tailnetSuffix  = "tail.lab"
	coreListen     = "127.0.0.1:7600"
	upstreamPort   = "9000"
	labModel       = "lab-model"
	upstreamReply  = "hello from the tailnetlab upstream"
)

func main() {
	upstream := flag.String("upstream", "", "serve the fake OpenAI-compatible upstream on this address, then nothing else (the lab runs this inside the home node)")
	devices := flag.Int("devices", 1, "how many device nodes to link to the home")
	keep := flag.Bool("keep", false, "leave the lab running after the scenario until standard input closes")
	flag.Parse()
	if *upstream != "" {
		if err := serveUpstream(*upstream); err != nil {
			fmt.Fprintln(os.Stderr, "tailnetlab:", err)
			os.Exit(1)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if why := unavailable(ctx); why != "" {
		fmt.Println("tailnetlab: skipped:", why)
		return
	}
	l := &lab{devices: *devices}
	err := l.run(ctx, *keep)
	l.teardown()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tailnetlab:", err)
		os.Exit(1)
	}
}

func unavailable(ctx context.Context) string {
	if runtime.GOOS != "linux" {
		return "the lab runs Linux containers with a TUN device, so it runs on Linux only"
	}
	if _, err := exec.LookPath("docker"); err != nil {
		return "docker is not installed"
	}
	if _, err := os.Stat("/dev/net/tun"); err != nil {
		return "/dev/net/tun is missing, so tailscaled cannot run in a container"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}").CombinedOutput(); err != nil {
		return "docker does not answer: " + strings.TrimSpace(string(out))
	}
	for _, image := range []string{headscaleImage, tailscaleImage} {
		if exec.CommandContext(ctx, "docker", "image", "inspect", image).Run() == nil {
			continue
		}
		pull, cancelPull := context.WithTimeout(context.Background(), 5*time.Minute)
		out, err := exec.CommandContext(pull, "docker", "pull", "-q", image).CombinedOutput()
		cancelPull()
		if err != nil {
			return "the image " + image + " (headscale or tailscaled) is missing and could not be pulled: " + strings.TrimSpace(string(out))
		}
	}
	return ""
}

type lab struct {
	devices    int
	dir        string
	network    string
	containers []string
	authKey    string
}

type node struct {
	coreID    string
	name      string
	container string
	key       string
	clientKey string
	dns       string
	ip        string
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func say(format string, a ...any) { fmt.Printf(format+"\n", a...) }

func run(ctx context.Context, limit time.Duration, stdin string, name string, args ...string) (string, error) {
	return runEnv(ctx, limit, stdin, nil, name, args...)
}

func runEnv(ctx context.Context, limit time.Duration, stdin string, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, out.String())
	}
	return out.String(), nil
}

func (l *lab) docker(ctx context.Context, args ...string) (string, error) {
	return run(ctx, 3*time.Minute, "", "docker", args...)
}

func (l *lab) teardown() {
	ctx := context.Background()
	for _, c := range slices.Backward(l.containers) {
		_, _ = run(ctx, time.Minute, "", "docker", "rm", "-f", c)
	}
	if l.network != "" {
		_, _ = run(ctx, time.Minute, "", "docker", "network", "rm", l.network)
	}
	if l.dir != "" {
		_ = os.RemoveAll(l.dir)
	}
}

func moduleRoot() (string, error) {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		return "", err
	}
	mod := strings.TrimSpace(string(out))
	if mod == "" || mod == os.DevNull {
		return "", errors.New("run the lab from the module root: go run ./tests/e2e/tailnetlab")
	}
	return filepath.Dir(mod), nil
}

func (l *lab) build(ctx context.Context) error {
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	bin := filepath.Join(l.dir, "bin")
	if err := os.MkdirAll(filepath.Join(bin, "openai-compatible"), 0o755); err != nil {
		return err
	}
	for _, b := range []struct{ out, pkg string }{
		{"pluxy", "./cmd/pluxy"},
		{"tailnetlab", "./tests/e2e/tailnetlab"},
		{filepath.Join("openai-compatible", "openai-compatible"), "./extensions/openai-compatible"},
	} {
		cmd := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", filepath.Join(bin, b.out), b.pkg)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("building %s: %w", b.pkg, err)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(root, "extensions", "openai-compatible", "pluxy-extension.json"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bin, "openai-compatible", "pluxy-extension.json"), manifest, 0o644); err != nil {
		return err
	}
	return os.Chmod(bin, 0o755)
}

const headscaleConfig = `server_url: http://headscale:8080
listen_addr: 0.0.0.0:8080
metrics_listen_addr: 127.0.0.1:9090
grpc_listen_addr: 127.0.0.1:50443
noise:
  private_key_path: /var/lib/headscale/noise_private.key
prefixes:
  v4: 100.64.0.0/10
  v6: fd7a:115c:a1e0::/48
  allocation: sequential
derp:
  server:
    enabled: false
  urls: []
  paths: [/etc/headscale/derp.yaml]
  auto_update_enabled: false
database:
  type: sqlite
  sqlite:
    path: /var/lib/headscale/db.sqlite
dns:
  magic_dns: true
  base_domain: ` + tailnetSuffix + `
  override_local_dns: false
  nameservers:
    global: []
unix_socket: /var/run/headscale/headscale.sock
unix_socket_permission: "0770"
policy:
  mode: file
  path: ""
log:
  level: warn
`

const derpMap = `regions:
  900:
    regionid: 900
    regioncode: lab
    regionname: lab
    nodes:
      - name: 900a
        regionid: 900
        hostname: derp.invalid
        ipv4: 127.0.0.1
        stunport: -1
        derpport: 1
`

func waitFor(ctx context.Context, what string, limit time.Duration, check func() (bool, error)) error {
	deadline := time.Now().Add(limit)
	var last error
	for {
		ok, err := check()
		if ok {
			return nil
		}
		last = err
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: not within %s (last: %v)", what, limit, last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (l *lab) headscale(ctx context.Context) error {
	hs := filepath.Join(l.dir, "headscale")
	for _, d := range []string{"etc", "lib"} {
		if err := os.MkdirAll(filepath.Join(hs, d), 0o777); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(hs, "etc", "config.yaml"), []byte(headscaleConfig), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(hs, "etc", "derp.yaml"), []byte(derpMap), 0o644); err != nil {
		return err
	}
	name := l.network + "-headscale"
	if _, err := l.docker(ctx, "run", "-d", "--name", name, "--network", l.network, "--network-alias", "headscale",
		"-v", filepath.Join(hs, "etc")+":/etc/headscale:ro", "-v", filepath.Join(hs, "lib")+":/var/lib/headscale", headscaleImage, "serve"); err != nil {
		return err
	}
	l.containers = append(l.containers, name)
	if err := waitFor(ctx, "headscale answers", time.Minute, func() (bool, error) {
		_, err := l.docker(ctx, "exec", name, "headscale", "users", "list")
		return err == nil, err
	}); err != nil {
		return err
	}
	if _, err := l.docker(ctx, "exec", name, "headscale", "users", "create", "lab"); err != nil {
		return err
	}
	out, err := l.docker(ctx, "exec", name, "headscale", "preauthkeys", "create", "--user", "1", "--reusable", "--expiration", "2h", "-o", "json")
	if err != nil {
		return err
	}
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &key); err != nil || key.Key == "" {
		return fmt.Errorf("headscale gave no pre-auth key: %v", err)
	}
	l.authKey = key.Key
	return nil
}

func (l *lab) startNode(ctx context.Context, name string) (*node, error) {
	n := &node{name: name, container: l.network + "-" + name, key: randomHex(24), clientKey: "sk-lab-" + randomHex(16)}
	if _, err := l.docker(ctx, "run", "-d", "--name", n.container, "--hostname", name, "--network", l.network,
		"--cap-add", "NET_ADMIN", "--device", "/dev/net/tun", "-v", filepath.Join(l.dir, "bin")+":/lab:ro",
		"--entrypoint", "sh", tailscaleImage, "-c", tailscaledLoop); err != nil {
		return nil, err
	}
	l.containers = append(l.containers, n.container)
	if err := waitFor(ctx, n.name+"'s tailscaled answers", time.Minute, func() (bool, error) {
		_, err := l.docker(ctx, "exec", n.container, "tailscale", "status", "--json")
		return err == nil, err
	}); err != nil {
		return nil, err
	}
	if _, err := runEnv(ctx, 2*time.Minute, "", []string{"TS_AUTHKEY=" + l.authKey}, "docker", "exec", "-e", "TS_AUTHKEY", n.container, "sh", "-c",
		`tailscale up --login-server=http://headscale:8080 --authkey="$TS_AUTHKEY" --hostname=`+name+` --accept-dns=true --netfilter-mode=off`); err != nil {
		return nil, err
	}
	return n, l.waitTailnet(ctx, n)
}

const tailscaledLoop = `mkdir -p /var/lib/tailscale /var/run/tailscale
while :; do
  tailscaled --state=/var/lib/tailscale/tailscaled.state --socket=/var/run/tailscale/tailscaled.sock --tun=tailscale0 >> /var/log/tailscaled.log 2>&1
  sleep 1
done`

func (l *lab) waitTailnet(ctx context.Context, n *node) error {
	return waitFor(ctx, n.name+" joins the tailnet", 2*time.Minute, func() (bool, error) {
		out, err := l.docker(ctx, "exec", n.container, "tailscale", "status", "--json")
		if err != nil {
			return false, err
		}
		var st struct {
			BackendState string
			Self         struct {
				DNSName      string
				TailscaleIPs []string
			}
		}
		if err := json.Unmarshal([]byte(out), &st); err != nil {
			return false, err
		}
		if st.BackendState != "Running" || st.Self.DNSName == "" || len(st.Self.TailscaleIPs) == 0 {
			return false, fmt.Errorf("state %s", st.BackendState)
		}
		n.dns, n.ip = strings.TrimSuffix(st.Self.DNSName, "."), st.Self.TailscaleIPs[0]
		return true, nil
	})
}

func (l *lab) startCore(ctx context.Context, n *node) error {
	cfg, err := json.Marshal(map[string]any{
		"listen":         coreListen,
		"client_keys":    []string{n.clientKey},
		"management_key": n.key,
		"extension":      map[string]any{"manifest": "/lab/openai-compatible/pluxy-extension.json", "accounts": []any{}},
	})
	if err != nil {
		return err
	}
	if _, err := run(ctx, time.Minute, string(cfg), "docker", "exec", "-i", n.container, "sh", "-c",
		"mkdir -p /root/core /root/home && cat > /root/core/config.json && chmod 600 /root/core/config.json"); err != nil {
		return err
	}
	if _, err := l.docker(ctx, "exec", "-d", "-e", "HOME=/root/home", n.container, "sh", "-c",
		"exec /lab/pluxy serve -config /root/core/config.json >> /root/core/core.log 2>&1"); err != nil {
		return err
	}
	return waitFor(ctx, n.name+"'s core answers", time.Minute, func() (bool, error) {
		_, err := l.docker(ctx, "exec", n.container, "wget", "-qO-", "http://"+coreListen+"/healthz")
		return err == nil, err
	})
}

func (l *lab) pluxy(ctx context.Context, n *node, stdin string, args ...string) (string, error) {
	argv := []string{"exec", "-i", "-e", "HOME=/root/home", "-e", "PLUXY_URL=http://" + coreListen, "-e", "PLUXY_MANAGEMENT_KEY", n.container, "/lab/pluxy"}
	return runEnv(ctx, 2*time.Minute, stdin, []string{"PLUXY_MANAGEMENT_KEY=" + n.key}, "docker", append(argv, args...)...)
}

func (l *lab) shown(ctx context.Context, n *node, stdin string, args ...string) (string, error) {
	say("\n$ [%s] pluxy %s", n.name, strings.Join(args, " "))
	out, err := l.pluxy(ctx, n, stdin, args...)
	fmt.Print(out)
	return out, err
}

func (l *lab) tailscale(ctx context.Context, n *node, args ...string) (string, error) {
	say("\n$ [%s] tailscale %s", n.name, strings.Join(args, " "))
	out, err := l.docker(ctx, append([]string{"exec", n.container, "tailscale"}, args...)...)
	fmt.Print(out)
	return out, err
}

func (l *lab) served(ctx context.Context, n *node) (string, error) {
	out, err := l.docker(ctx, "exec", n.container, "tailscale", "serve", "status", "--json")
	return strings.Join(strings.Fields(out), ""), err
}

func (l *lab) run(ctx context.Context, keep bool) error {
	if l.devices < 1 {
		return errors.New("-devices takes 1 or more")
	}
	dir, err := os.MkdirTemp("", "pluxy-tailnetlab-")
	if err != nil {
		return err
	}
	l.dir = dir
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	if err := l.build(ctx); err != nil {
		return err
	}
	l.network = "pluxy-tailnetlab-" + randomHex(4)
	if _, err := l.docker(ctx, "network", "create", l.network); err != nil {
		return err
	}
	if err := l.headscale(ctx); err != nil {
		return err
	}
	home, err := l.startNode(ctx, "home")
	if err != nil {
		return err
	}
	var devs []*node
	for i := 1; i <= l.devices; i++ {
		d, err := l.startNode(ctx, fmt.Sprintf("device%d", i))
		if err != nil {
			return err
		}
		devs = append(devs, d)
	}
	for _, n := range append([]*node{home}, devs...) {
		if err := l.startCore(ctx, n); err != nil {
			return err
		}
	}
	if _, err := l.docker(ctx, "exec", "-d", home.container, "/lab/tailnetlab", "-upstream", "0.0.0.0:"+upstreamPort); err != nil {
		return err
	}
	say("tailnetlab: headscale %s, tailscale %s; home %s (%s), %d device(s); every core listens on %s in its own node", headscaleImage, tailscaleImage, home.dns, home.ip, len(devs), coreListen)

	if err := l.scenario(ctx, home, devs); err != nil {
		return err
	}
	if keep {
		info, _ := json.Marshal(map[string]any{"network": l.network, "home": home.container, "devices": len(devs), "dir": l.dir})
		say("\n%s\ntailnetlab: kept running; close standard input to stop it", info)
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
	return nil
}

func exitedWith(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

func expect(out, want string) error {
	if !strings.Contains(out, want) {
		return fmt.Errorf("expected %q in:\n%s", want, out)
	}
	return nil
}

func (l *lab) checkDevices(ctx context.Context, home *node, devs []*node, online bool) error {
	err := waitFor(ctx, "the home's device list", time.Minute, func() (bool, error) {
		out, err := l.pluxy(ctx, home, "", "device", "list", "--json")
		if err != nil {
			return false, err
		}
		var list mgmt.DevicesReply
		if err := json.Unmarshal([]byte(out), &list); err != nil {
			return false, err
		}
		if len(list.Devices) != len(devs) {
			return false, fmt.Errorf("listed %d devices, want %d", len(list.Devices), len(devs))
		}
		for _, d := range devs {
			i := slices.IndexFunc(list.Devices, func(v mgmt.Device) bool { return v.ID == d.coreID })
			if i < 0 {
				return false, fmt.Errorf("%s is missing", d.name)
			}
			got := list.Devices[i]
			if got.Online != online || got.Address != "127.0.0.1" || got.Requests == nil || got.Requests.LastHour != 1 {
				return false, fmt.Errorf("%s: online=%t, address=%q, requests=%+v; want online=%t, loopback and one request", d.name, got.Online, got.Address, got.Requests, online)
			}
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	_, err = l.shown(ctx, home, "", "device", "list")
	return err
}

func (l *lab) scenario(ctx context.Context, home *node, devs []*node) error {
	say("\n== 1. Tailscale on the home, as core reads it")
	out, err := l.shown(ctx, home, "", "network")
	if err != nil {
		return err
	}
	if err := expect(out, "Tailscale: running"); err != nil {
		return err
	}

	say("\n== 2. Before sharing, the home has no address a device can reach")
	if out, err = l.shown(ctx, home, "", "device", "add"); err != nil {
		return err
	}
	if err := expect(out, "pluxy network share tailscale"); err != nil {
		return err
	}

	say("\n== 3. Share the home on the tailnet")
	url := "http://" + home.dns + ":80"
	if out, err = l.shown(ctx, home, "", "network", "share", "tailscale"); err != nil {
		return err
	}
	if err := expect(out, "core is shared through Tailscale at "+url); err != nil {
		return err
	}
	if _, err := l.tailscale(ctx, home, "serve", "status"); err != nil {
		return err
	}

	say("\n== 4. A sign-in on the home, which it lends to its devices")
	upstream := "http://" + home.dns + ":" + upstreamPort + "/v1"
	if _, err = l.shown(ctx, home, "sk-lab-upstream-"+randomHex(8)+"\n", "account", "add", "pluxy/openai-compatible", "--input", "base_url="+upstream); err != nil {
		return err
	}

	say("\n== 5. The home gives the tailnet address first")
	if out, err = l.shown(ctx, home, "", "device", "add", "--for", "30m"); err != nil {
		return err
	}
	if err := expect(out, "on the device, run: pluxy link "+url+" (tailnet)"); err != nil {
		return err
	}

	for _, d := range devs {
		say("\n== 6. %s links to the home at its MagicDNS name, and the home approves it", d.name)
		began := time.Now()
		if err := waitFor(ctx, d.name+" reaches the home's share over the tailnet", 2*time.Minute, func() (bool, error) {
			_, err := l.docker(ctx, "exec", d.container, "wget", "-qO-", "-T", "3", url+"/.well-known/pluxy")
			return err == nil, err
		}); err != nil {
			return err
		}
		say("(%s reached %s/.well-known/pluxy after %s)", d.name, url, time.Since(began).Round(time.Second))
		if out, err = l.shown(ctx, d, "", "link", url, "--no-wait", "--json"); err != nil && !exitedWith(err, 7) {
			return err
		}
		var asked mgmt.LinkStatus
		for line := range strings.Lines(out) {
			if strings.HasPrefix(line, `{"state"`) {
				_ = json.Unmarshal([]byte(line), &asked)
			}
		}
		if asked.Match == "" {
			return errors.New("pluxy link --json printed no match phrase")
		}
		d.coreID = asked.CoreID
		if _, err := l.shown(ctx, home, "", "device", "approve", asked.Match); err != nil {
			return err
		}
		if err := waitFor(ctx, d.name+" is online with its home", time.Minute, func() (bool, error) {
			out, err := l.pluxy(ctx, d, "", "link", "status", "--json")
			var s mgmt.LinkStatus
			if err != nil || json.Unmarshal([]byte(out), &s) != nil {
				return false, err
			}
			return s.State == "linked" && s.Connection == "online", fmt.Errorf("%s %s", s.State, s.Connection)
		}); err != nil {
			return err
		}
		if _, err := l.shown(ctx, d, "", "link", "status"); err != nil {
			return err
		}

		say("\n== 7. A request through %s, on the account the home lent it", d.name)
		if err := waitFor(ctx, d.name+" serves "+labModel, time.Minute, func() (bool, error) {
			out, err := l.pluxy(ctx, d, "", "model", "list", "--json")
			return err == nil && strings.Contains(out, labModel), err
		}); err != nil {
			return err
		}
		body := `{"model":"` + labModel + `","messages":[{"role":"user","content":"hi"}]}`
		say("\n$ [%s] POST /v1/chat/completions with %s's own client key", d.name, d.name)
		out, err = runEnv(ctx, time.Minute, "", []string{"LAB_CLIENT_KEY=" + d.clientKey}, "docker", "exec", "-e", "LAB_CLIENT_KEY", d.container, "sh", "-c",
			`wget -qO- --header "Authorization: Bearer $LAB_CLIENT_KEY" --header "Content-Type: application/json" --post-data "$0" http://`+coreListen+`/v1/chat/completions`, body)
		fmt.Println(out)
		if err != nil {
			return err
		}
		if err := expect(out, upstreamReply); err != nil {
			return err
		}
	}
	if err := l.checkDevices(ctx, home, devs, true); err != nil {
		return err
	}

	say("\n== 8. The share survives a restart of the home's tailscaled, with its state, while core runs on")
	before, err := l.served(ctx, home)
	if err != nil {
		return err
	}
	pid, err := l.docker(ctx, "exec", home.container, "pidof", "tailscaled")
	if err != nil {
		return err
	}
	say("$ kill %s   # tailscaled in the home node; a loop starts it again with the same state", strings.TrimSpace(pid))
	if _, err := l.docker(ctx, "exec", home.container, "kill", strings.TrimSpace(pid)); err != nil {
		return err
	}
	if err := waitFor(ctx, "a new tailscaled", time.Minute, func() (bool, error) {
		now, err := l.docker(ctx, "exec", home.container, "pidof", "tailscaled")
		return err == nil && strings.TrimSpace(now) != strings.TrimSpace(pid), err
	}); err != nil {
		return err
	}
	if err := l.waitTailnet(ctx, home); err != nil {
		return err
	}
	after, err := l.served(ctx, home)
	if err != nil {
		return err
	}
	if after != before {
		return fmt.Errorf("after its restart, Tailscale serves something else:\nbefore %s\nafter  %s", before, after)
	}
	say("tailscale serve status --json is the same before and after the restart: %s", after)
	if out, err = l.shown(ctx, home, "", "network"); err != nil {
		return err
	}
	if err := expect(out, "core is shared at "+url); err != nil {
		return err
	}
	for _, d := range devs {
		if !slices.Contains(strings.Fields(strings.ReplaceAll(out, ",", " ")), d.ip) {
			return fmt.Errorf("network did not list %s at %s", d.name, d.ip)
		}
		if err := waitFor(ctx, d.name+" is back online with its home", 2*time.Minute, func() (bool, error) {
			out, err := l.pluxy(ctx, d, "", "link", "status", "--json")
			var s mgmt.LinkStatus
			if err != nil || json.Unmarshal([]byte(out), &s) != nil {
				return false, err
			}
			return s.Connection == "online", fmt.Errorf("%s", s.Connection)
		}); err != nil {
			return err
		}
		say("%s is online with its home again", d.name)
	}

	if err := l.checkDevices(ctx, home, devs, true); err != nil {
		return err
	}

	say("\n== 9. Core puts its share back when it goes missing")
	if _, err := l.tailscale(ctx, home, "serve", "reset"); err != nil {
		return err
	}
	if err := waitFor(ctx, "the share is back", 75*time.Second, func() (bool, error) {
		s, err := l.served(ctx, home)
		return err == nil && strings.Contains(s, "http://"+coreListen), err
	}); err != nil {
		return err
	}
	if out, err = l.docker(ctx, "exec", home.container, "grep", "tailscale:", "/root/core/core.log"); err != nil {
		return err
	}
	fmt.Print(out)
	if err := expect(out, "was gone; pluxy put it back"); err != nil {
		return err
	}

	say("\n== 10. Unshare removes only pluxy's route")
	if _, err := l.docker(ctx, "exec", home.container, "tailscale", "serve", "--bg", "--http=80", "--set-path=/other", "http://127.0.0.1:9000"); err != nil {
		return err
	}
	if out, err = l.shown(ctx, home, "", "network", "unshare", "tailscale"); err != nil {
		return err
	}
	if err := expect(out, "core is not shared through Tailscale"); err != nil {
		return err
	}
	if out, err = l.tailscale(ctx, home, "serve", "status", "--json"); err != nil {
		return err
	}
	if strings.Contains(out, coreListen) || !strings.Contains(out, "/other") {
		return fmt.Errorf("after unsharing, Tailscale serves:\n%s", out)
	}
	if err := l.checkDevices(ctx, home, devs, false); err != nil {
		return err
	}
	say("\ntailnetlab: every step passed")
	return nil
}

func serveUpstream(addr string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"`+labModel+`","object":"model","owned_by":"tailnetlab"}]}`)
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"`+labModel+`","choices":[{"index":0,"delta":{"role":"assistant","content":"`+upstreamReply+`"},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"`+labModel+`","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":6,"total_tokens":7}}`+"\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c1","object":"chat.completion","created":1,"model":"`+labModel+`","choices":[{"index":0,"message":{"role":"assistant","content":"`+upstreamReply+`"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":6,"total_tokens":7}}`)
	})
	return http.ListenAndServe(addr, mux)
}
