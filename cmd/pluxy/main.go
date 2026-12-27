package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/home"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/logfile"
	"github.com/stdotwork/pluxy/internal/network"
	"github.com/stdotwork/pluxy/internal/pages"
	"github.com/stdotwork/pluxy/internal/panel"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/internal/thismachine"
)

func main() {
	log.SetPrefix("pluxy: ")
	log.SetFlags(0)
	args := os.Args[1:]
	args, code, handled := runLeadingFlags(args, os.Stdin, os.Stdout, os.Stderr, os.Getenv, isInteractive(os.Stdin))
	switch {
	case handled:
		os.Exit(code)
	case len(args) > 0 && isHelpFlag(args[0]):
		os.Exit(runHelp(args[1:], os.Stdout, os.Stderr, os.Getenv))
	case len(args) == 0 && isInteractive(os.Stdin) && stdoutIsTerminal(os.Stdout):
		os.Exit(runHere(os.Stdout, os.Stderr, os.Getenv))
	case len(args) == 0 || strings.HasPrefix(args[0], "-"):
		serve(args)
	case args[0] == "serve":
		serve(args[1:])
	case args[0] == "init":
		os.Exit(initConfig(args[1:], os.Stdout, os.Stderr, os.Getenv))
	case args[0] == "version":
		os.Exit(runVersion(args[1:], os.Stdout, os.Stderr))
	case args[0] == "completion":
		os.Exit(runCompletion(args[1:], os.Stdout, os.Stderr))
	case args[0] == "mcp":
		os.Exit(runMCP(args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv))
	case args[0] == completeWord:
		os.Exit(runComplete(args[1:], os.Stdout, os.Getenv))
	default:
		os.Exit(runCLI(args, os.Stdout, os.Stderr, os.Getenv))
	}
}

func serve(args []string) {
	if code := runServe(args, os.Stdout, os.Stderr, serveAndRestart); code != exitOK {
		os.Exit(code)
	}
}

type listenFlag struct {
	host    string
	port    int
	portSet bool
}

type serveOptions struct {
	configPath   string
	byRule       bool
	safeMode     bool
	watch        time.Duration
	bundled      string
	listenFD     int
	ownsListenFD bool
	tries        []string
	listen       listenFlag
	kept         net.Listener
	trial        *updateTrial
}

type serveFlags struct {
	config   *string
	safeMode *bool
	watch    *time.Duration
	bundled  *string
	version  *bool
	asJSON   *bool
	listenFD *int
	ownFD    *bool
	listen   *string
	port     *int
	tries    *sourceFlags
}

func defineServeFlags(fs *flag.FlagSet) serveFlags {
	var f serveFlags
	f.config = fs.String("config", "", "path to the config file (default: the config in pluxy's home; a config.json in this folder is read only when named here)")
	f.safeMode = fs.Bool("safe-mode", false, "start no extensions: client requests fail, the management API works")
	f.watch = fs.Duration("watch-interval", time.Second, "how often to look for config file changes (0: do not watch)")
	f.bundled = fs.String("bundled", "", "index of the registry of bundled packages (default: bundled/index.json beside this program, when it exists)")
	f.version = fs.Bool("version", false, "print the build's version, commit and build date, then exit")
	f.asJSON = fs.Bool("json", false, "with --version: print the build's version, commit and build date as JSON")
	f.listenFD = fs.Int("listen-fd", -1, "serve on the listening TCP socket inherited at this file descriptor instead of binding listen (for a program that starts core and keeps the socket)")
	f.ownFD = fs.Bool("own-listen-fd", false, "with -listen-fd: the socket is core's own, handed over by the core this one replaces on pluxy update, so core may move to another port and restart itself in place")
	f.listen = fs.String("listen", "", "serve on this `address` for this run instead of the config's listen, such as 127.0.0.1:7600 or 0.0.0.0:7600; on a first start the new config gets it (a change that lasts is the \"listen\" setting in the config, or Settings in the panel)")
	f.port = fs.Int("port", 0, "serve on this port, at the config's address, for this run instead of the config's port (0: a free port); on a first start the new config gets it")
	f.tries = new(sourceFlags)
	fs.Var(f.tries, "ext", "try a package for this run of core: a `source` as pluxy ext install takes it, with a registry URL's package ID after a space (may be repeated)")
	return f
}

func runServe(args []string, stdout, stderr io.Writer, start func(serveOptions) error) int {
	fs := flag.NewFlagSet("pluxy serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sf := defineServeFlags(fs)
	configPath, safeMode, watch, bundled, version, asJSON, listenFD, tries, listenAddr, listenPort := sf.config, sf.safeMode, sf.watch, sf.bundled, sf.version, sf.asJSON, sf.listenFD, sf.tries, sf.listen, sf.port
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: pluxy [serve] [flags]   run core in the foreground until Ctrl-C; pluxy help lists the client commands")
		fmt.Fprintln(fs.Output(), "  to keep pluxy running in the background, pluxy setup starts it for you (a service where systemd runs and on Windows, else a background process that logs to background.log in the logs folder beside its config); pluxy service install makes it a service")
		printExamples(fs.Output(), "serve")
		fmt.Fprintln(fs.Output(), "\nflags:")
		printFlagDefaults(fs.Output(), fs)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fs.Usage()
			return exitOK
		}
		if *asJSON || wantsJSON(args) {
			printError(stderr, true, usageError{err.Error()})
			return exitUsage
		}
		fs.SetOutput(stderr)
		fmt.Fprintln(stderr, err)
		fs.Usage()
		return exitUsage
	}
	if fs.NArg() > 0 {
		msg := fmt.Sprintf("unexpected argument %q (pluxy help lists the commands)", fs.Arg(0))
		if *asJSON || wantsJSON(args) {
			printError(stderr, true, usageError{msg})
			return exitUsage
		}
		fmt.Fprintf(stderr, "pluxy: %s\n", msg)
		return exitUsage
	}
	if *version {
		if *asJSON {
			v, c, d := buildinfo.Get()
			b, _ := json.Marshal(struct {
				Version string `json:"version"`
				Commit  string `json:"commit"`
				Built   string `json:"built"`
			}{Version: v, Commit: c, Built: d})
			fmt.Fprintf(stdout, "%s\n", b)
			return exitOK
		}
		fmt.Fprintln(stdout, buildinfo.Line())
		return exitOK
	}
	if *asJSON {
		printError(stderr, true, usageError{"--json goes with --version; pluxy serve runs core and does not take --json"})
		return exitUsage
	}
	if *watch < 0 {
		fmt.Fprintln(stderr, "pluxy: -watch-interval must be 0 or a positive duration, such as 1s (0: do not watch)")
		return exitUsage
	}
	listenFDSet, portSet := false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "listen-fd":
			listenFDSet = true
		case "port":
			portSet = true
		}
	})
	if *sf.ownFD && !listenFDSet {
		fmt.Fprintln(stderr, "pluxy: -own-listen-fd goes with -listen-fd")
		return exitUsage
	}
	if listenFDSet && *listenFD < 0 {
		fmt.Fprintln(stderr, "pluxy: -listen-fd must be a non-negative file descriptor")
		return exitUsage
	}
	listen := listenFlag{port: *listenPort, portSet: portSet}
	switch {
	case *listenAddr != "" && portSet:
		fmt.Fprintln(stderr, "pluxy: give --listen or --port, not both: --listen has the port in it")
		return exitUsage
	case (*listenAddr != "" || portSet) && listenFDSet:
		fmt.Fprintln(stderr, "pluxy: --listen-fd serves on a socket already open, so --listen and --port do not go with it")
		return exitUsage
	case portSet && (*listenPort < 0 || *listenPort > 65535):
		fmt.Fprintf(stderr, "pluxy: --port must be between 0 and 65535, got %d\n", *listenPort)
		return exitUsage
	case *listenAddr != "":
		h, p, err := net.SplitHostPort(*listenAddr)
		n, perr := strconv.Atoi(p)
		if err != nil || perr != nil || n < 0 || n > 65535 || net.ParseIP(h) == nil {
			fmt.Fprintf(stderr, "pluxy: --listen %q is not an IP address and port, such as 127.0.0.1:7600 or 0.0.0.0:7600\n", *listenAddr)
			return exitUsage
		}
		listen = listenFlag{host: h, port: n, portSet: true}
	}
	path, byRule := *configPath, false
	if path == "" {
		p, _, err := defaultConfig(os.Getenv)
		if err != nil {
			log.Print(err)
			return exitFailed
		}
		path, byRule = p, true
	}
	if err := start(serveOptions{configPath: path, byRule: byRule, safeMode: *safeMode, watch: *watch, bundled: *bundled, listenFD: *listenFD, ownsListenFD: *sf.ownFD, tries: *tries, listen: listen}); err != nil {
		log.Print(err)
		return exitFailed
	}
	return exitOK
}

func listenAddress(configured string, want listenFlag) string {
	if !want.portSet {
		return configured
	}
	host := want.host
	if host == "" {
		host, _, _ = net.SplitHostPort(configured)
	}
	return net.JoinHostPort(host, strconv.Itoa(want.port))
}

func listen(addr string, fd int) (net.Listener, error) {
	if fd < 0 {
		return net.Listen("tcp", addr)
	}
	if fd <= 2 {
		return nil, fmt.Errorf("-listen-fd %d: a standard stream is not a listening socket", fd)
	}
	f := os.NewFile(uintptr(fd), "listen-fd")
	if f == nil {
		return nil, fmt.Errorf("-listen-fd %d: not an open file", fd)
	}
	defer f.Close()
	ln, err := net.FileListener(f)
	if err != nil {
		return nil, fmt.Errorf("-listen-fd %d: %w", fd, err)
	}
	if _, ok := ln.(*net.TCPListener); !ok {
		ln.Close()
		return nil, fmt.Errorf("-listen-fd %d: not a TCP socket", fd)
	}
	return ln, nil
}

const (
	initPortEnv        = "PLUXY_INIT_PORT"
	initListenEnv      = "PLUXY_INIT_LISTEN"
	initPagesListenEnv = "PLUXY_INIT_PAGES_LISTEN"
)

func initPagesListen(getenv func(string) string) (string, error) {
	v := getenv(initPagesListenEnv)
	if v == "" {
		return "", nil
	}
	h, p, err := net.SplitHostPort(v)
	n, perr := strconv.Atoi(p)
	if err != nil || perr != nil || n < 0 || n > 65535 || net.ParseIP(h) == nil {
		return "", fmt.Errorf("%s=%q is not an IP address and port, such as 0.0.0.0:8401", initPagesListenEnv, v)
	}
	return v, nil
}

func initListen(getenv func(string) string) (host string, port int, err error) {
	host, port = "127.0.0.1", -1
	if v := getenv(initListenEnv); v != "" {
		h, p, err := net.SplitHostPort(v)
		n, perr := strconv.Atoi(p)
		if err != nil || perr != nil || n < 0 || n > 65535 || net.ParseIP(h) == nil {
			return "", 0, fmt.Errorf("%s=%q is not an IP address and port, such as 0.0.0.0:8400", initListenEnv, v)
		}
		return h, n, nil
	}
	if v := getenv(initPortEnv); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 0 || p > 65535 {
			return "", 0, fmt.Errorf("%s=%q is not a port", initPortEnv, v)
		}
		port = p
	}
	return host, port, nil
}

func firstStart(configPath string, inHome, inherited bool, want listenFlag) (key string, wrote bool, err error) {
	if _, err := os.Stat(configPath); !errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if inHome {
		if app, err := home.AppCoreConfig(os.Getenv); err == nil && exists(app) {
			return "", false, fmt.Errorf("there is no config in pluxy's home, %s, and the desktop app keeps a pluxy of its own, with its own keys and accounts, at %s. "+
				"A first start here would make a second pluxy beside it, so none was written. "+
				"To run the app's core while the app is not running it: pluxy serve -config %s. To make a new, separate pluxy in pluxy's home: pluxy init",
				configPath, app, quoteArg(app))
		}
	}
	host, port, err := initListen(os.Getenv)
	if err != nil {
		return "", false, err
	}
	if want.host != "" {
		host = want.host
	}
	if want.portSet {
		port = want.port
	}
	pagesListen, err := initPagesListen(os.Getenv)
	if err != nil {
		return "", false, err
	}
	fc, err := core.WriteFirstConfigOn(configPath, host, port, pagesListen)
	if errors.Is(err, fs.ErrExist) {
		return "", false, nil
	}
	show := stderrShows(os.Stderr)
	var refused *home.Refusal
	if errors.As(err, &refused) {
		return "", false, errors.New(refused.Text(show))
	}
	if err != nil {
		return "", false, fmt.Errorf("no config at %s, and a first one could not be written: %s", show(configPath), show(err.Error()))
	}
	if inherited {
		log.Printf("first start: wrote a new config, %s, serving on the inherited socket; its client key is in that file, and its management key only as a hash (pluxy key rotate-management --show-key --config %s makes a management key and shows it once)", fc.Path, quoteArg(fc.Path))
		return "", true, nil
	}
	log.Printf("first start: wrote a new config, %s, listening on %s; its client key is in that file, and its management key only as a hash (pluxy key rotate-management --show-key --config %s makes a management key and shows it once)", fc.Path, fc.Listen, quoteArg(fc.Path))
	return fc.ManagementKey, true, nil
}

func listeningLine(scheme, configured, bound string) string {
	addr, _ := network.DisplayListen(configured, bound)
	return fmt.Sprintf("listening on %s://%s", scheme, addr)
}

func everyAddressLine(scheme, bound string) string {
	_, every := network.DisplayListen("", bound)
	if !every {
		return ""
	}
	_, port, err := net.SplitHostPort(bound)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("that is every address of this computer; on this computer open %s://127.0.0.1:%s", scheme, port)
}

func extensionPagesLine(configured, bound string) string {
	addr, _ := network.DisplayListen(configured, bound)
	return fmt.Sprintf("extension pages on http://%s", addr)
}

func setupTarget(local, configArg, listen string, moved bool) string {
	target := ""
	if configArg != "" {
		target += " --config " + quoteArg(configArg)
	}
	if _, port, err := net.SplitHostPort(listen); moved || err != nil || port == "0" {
		target += " --url " + local
	}
	return target
}

func firstKeyLines(panelBuilt bool, local, target, key string) []string {
	rotate := "pluxy key rotate-management --show-key" + target
	lines := []string{setupNextLine(panelBuilt, target)}
	if panelBuilt {
		lines = append(lines, fmt.Sprintf("to open %s%s yourself, sign in with this management key: %s", local, panel.Prefix, key))
	} else {
		lines = append(lines, "the management key is: "+key)
	}
	return append(lines, fmt.Sprintf("the management key is shown only now and pluxy keeps only its hash; if it is lost, %s makes a new one", rotate))
}

func setupStartLine(panelBuilt bool, local, configArg, listen string, moved bool) string {
	return setupNextLine(panelBuilt, setupTarget(local, configArg, listen, moved))
}

func setupNextLine(panelBuilt bool, target string) string {
	if !panelBuilt {
		return "first-run setup is not finished. Next: run pluxy setup" + target
	}
	return fmt.Sprintf("first-run setup is not finished. Next, in another terminal: run pluxy panel%s to finish it in your browser, or pluxy setup%s to finish it in the terminal", target, target)
}

func otherComputerLine(listen string, allowRemote bool, file string, secure bool) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	scheme := "http"
	if secure {
		scheme = "https"
	}
	address := fmt.Sprintf("%s://<this computer's address>:%s%s", scheme, port, panel.Prefix)
	ip := net.ParseIP(host)
	switch {
	case thismachine.IsLoopback(host):
		return fmt.Sprintf(`that address works only on this computer. To open the panel from another computer, set "listen" to "0.0.0.0:%s" and "management_allow_remote" to true in %s (Settings in the panel sets both), restart pluxy, then open %s there`, port, quoteArg(file), address)
	case allowRemote:
		if host == "" || ip != nil && ip.IsUnspecified() {
			return fmt.Sprintf("another computer opens the panel at %s, using this computer's address in place of the one above", address)
		}
		return ""
	case host == "" || ip != nil && ip.IsUnspecified():
		return fmt.Sprintf(`another computer opens the panel at %s, using this computer's address in place of the one above, after "management_allow_remote" is set to true in %s (Settings in the panel sets it), or its sign-in is refused`, address, quoteArg(file))
	default:
		return fmt.Sprintf(`another computer opens the panel at the address above after "management_allow_remote" is set to true in %s (Settings in the panel sets it), or its sign-in is refused`, quoteArg(file))
	}
}

type initResult struct {
	Config               string `json:"config"`
	Listen               string `json:"listen"`
	Home                 bool   `json:"home"`
	AppConfig            string `json:"app_config,omitempty"`
	ManagementKeyCommand string `json:"management_key_command"`
}

type initFlags struct {
	config *string
	port   *int
	asJSON *bool
}

func defineInitFlags(fs *flag.FlagSet) initFlags {
	return initFlags{
		config: fs.String("config", "", "where to write the config file (default: config.json in pluxy's home); an existing file is never replaced"),
		port:   fs.Int("port", 0, "the port core listens on (default: 7589, or the next free port when 7589 is taken; 0: a free port)"),
		asJSON: fs.Bool("json", false, "print the file written, its listen address and whether it is pluxy's home config as one JSON object on standard output, never a key; errors go to standard error as {\"error\":{\"code\",\"message\"}}"),
	}
}

func initConfig(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs := flag.NewFlagSet("pluxy init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	inf := defineInitFlags(fs)
	configPath, port, asJSON := inf.config, inf.port, inf.asJSON
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintln(out, "usage: pluxy init [-config file] [-port n] [-json]")
		fmt.Fprintln(out, "  write a first config: listening on 127.0.0.1, with a new client key and management key (the management key only as a hash; on a terminal it is shown once)")
		printExamples(out, "init")
		fmt.Fprintln(out, "\nflags:")
		printFlagDefaults(fs.Output(), fs)
	}
	fail := func(code int, err error) int {
		printError(stderr, true, err)
		return code
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fs.Usage()
			return exitOK
		}
		if wantsJSON(args) {
			return fail(exitUsage, usageError{err.Error() + ". See pluxy init -h."})
		}
		fmt.Fprintf(stderr, "pluxy: %v. See pluxy init -h.\n", err)
		return exitUsage
	}
	portSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "port" {
			portSet = true
		}
	})
	if fs.NArg() > 0 {
		msg := fmt.Sprintf("unexpected argument %q; usage: pluxy init [-config file] [-port n] [-json]", fs.Arg(0))
		printError(stderr, *asJSON || wantsJSON(args), usageError{msg})
		return exitUsage
	}
	portVal := -1
	if portSet {
		if *port < 0 || *port > 65535 {
			if *asJSON {
				return fail(exitUsage, usageError{fmt.Sprintf("-port must be between 0 and 65535, got %d. See pluxy init -h.", *port)})
			}
			fmt.Fprintf(stderr, "pluxy: -port must be between 0 and 65535, got %d. See pluxy init -h.\n", *port)
			return exitUsage
		}
		portVal = *port
	}
	path, src := *configPath, fromFlag
	if path == "" {
		p, s, err := defaultConfig(getenv)
		if err != nil {
			if *asJSON {
				return fail(exitFailed, err)
			}
			fmt.Fprintf(stderr, "pluxy: %v\n", err)
			return exitFailed
		}
		path, src = p, s
	}
	fc, err := core.WriteFirstConfig(path, portVal)
	if err != nil {
		var refused *home.Refusal
		if errors.As(err, &refused) {
			if *asJSON {
				return fail(exitFailed, errors.New(refused.Text(stderrShows(stderr))))
			}
			fmt.Fprintf(stderr, "pluxy: %s\n", refused.Text(stderrShows(stderr)))
			return exitFailed
		}
		if errors.Is(err, os.ErrExist) {
			var pe *os.PathError
			if errors.As(err, &pe) && pe.Path != "" {
				path = pe.Path
			}
			msg := fmt.Sprintf("%s already exists. Start core with: pluxy serve -config %s, or pick another file with -config.", path, quoteArg(path))
			if src == fromHome {
				msg = fmt.Sprintf("%s already exists: pluxy's home has a config. Start core with: pluxy serve, or pick another file with -config.", path)
			}
			if *asJSON {
				return fail(exitChange, changeRefused{msg})
			}
			fmt.Fprintf(stderr, "pluxy: %s\n", msg)
			return exitChange
		}
		printError(stderr, *asJSON, err)
		return exitFailed
	}
	rotate := "pluxy key rotate-management --show-key --config " + quoteArg(fc.Path)
	app := ""
	if src == fromHome {
		if p, err := home.AppCoreConfig(getenv); err == nil && exists(p) {
			app = p
		}
	}
	if *asJSON {
		b, _ := json.Marshal(initResult{Config: fc.Path, Listen: fc.Listen, Home: src == fromHome, AppConfig: app, ManagementKeyCommand: rotate})
		fmt.Fprintf(stdout, "%s\n", b)
		return exitOK
	}
	fmt.Fprintf(stdout, "wrote %s: core listens on %s; its client key is in that file, and its management key only as a hash\n", fc.Path, fc.Listen)
	if stdoutIsTerminal(stdout) {
		fmt.Fprintf(stdout, "management key (shown once, kept nowhere in clear): %s\n", fc.ManagementKey)
		fmt.Fprintf(stderr, "Keep it to sign in to the web panel, or to manage this pluxy from another computer: pluxy keeps only its hash. If it is lost, %s makes a new one while core runs.\n", rotate)
	} else {
		fmt.Fprintf(stderr, "The management key was not shown, as standard output is not a terminal. pluxy commands on this computer need none while core runs; for the web panel or another computer, %s makes one and shows it once.\n", rotate)
	}
	if src == fromHome {
		fmt.Fprintf(stderr, "This is pluxy's home: pluxy serve and the pluxy commands find it from any folder.\n")
		if app != "" {
			fmt.Fprintf(stderr, "The desktop app keeps a separate pluxy at %s, with its own keys and accounts; this new one shares none of them.\n", app)
		}
	}
	return exitOK
}

func alreadyRuns(configPath string, byRule bool, err error) error {
	t, _, answered := holderStatus(&invocation{ctx: context.Background(), getenv: os.Getenv}, configPath)
	if !answered {
		return err
	}
	stop := "pluxy stop"
	if !byRule {
		stop += " --config " + quoteArg(configPath)
	}
	return fmt.Errorf("this pluxy already runs at %s: %s stops it", t.url, stop)
}

var startedProgram, startedProgramFile = programAtStart()

func programAtStart() (string, os.FileInfo) {
	path, err := os.Executable()
	if err != nil {
		return "", nil
	}
	file, err := os.Stat(path)
	if err != nil {
		return path, nil
	}
	return path, file
}

func defaultBundled() string {
	if startedProgram == "" {
		return ""
	}
	return bundledBeside(startedProgram)
}

// os.Executable on macOS names the link the program was started through, such as the
// ~/.local/bin/pluxy that install.sh makes, not the file it points to:
// https://pkg.go.dev/os#Executable
func bundledBeside(program string) string {
	if resolved, err := filepath.EvalSymlinks(program); err == nil {
		program = resolved
	}
	p := filepath.Join(filepath.Dir(program), "bundled", "index.json")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

type eachWriter []io.Writer

func (ws eachWriter) Write(p []byte) (int, error) {
	for _, w := range ws {
		_, _ = w.Write(p)
	}
	return len(p), nil
}

func run(o serveOptions) error {
	for {
		restart, err := runOnce(&o)
		if err != nil || !restart {
			return err
		}
		o.listen, o.listenFD, o.ownsListenFD = listenFlag{}, -1, false
		log.Print("restarting")
	}
}

func runOnce(o *serveOptions) (restart bool, err error) {
	configPath, byRule, safeMode, watch, bundled, listenFD, tries := o.configPath, o.byRule, o.safeMode, o.watch, o.bundled, o.listenFD, o.tries
	if bundled == "" {
		bundled = defaultBundled()
	} else if abs, err := filepath.Abs(bundled); err == nil {
		bundled = abs
	}
	logs := logfile.New(core.LogsDir(configPath))
	logOut := eachWriter{service.ProcessOutput(os.Stderr, configPath), logs}
	log.SetOutput(logOut)
	fmt.Fprintln(logOut, buildinfo.Line())
	var ln net.Listener
	if listenFD >= 0 {
		l, err := listen("", listenFD)
		if err != nil {
			return false, err
		}
		ln = l
	}
	if byRule {
		log.Printf("config: %s (pluxy's home)", configPath)
		if ignored := ignoredFolderConfig(configPath); ignored != "" {
			log.Printf("config: %s, in this folder, was not used: pluxy serve -config config.json serves it", ignored)
		}
	}
	firstKey, wroteConfig, err := firstStart(configPath, byRule, ln != nil, o.listen)
	if err != nil {
		if ln != nil {
			ln.Close()
		}
		return false, err
	}
	if wroteConfig {
		o.listen = listenFlag{}
	}
	c, err := core.Start(core.Options{ConfigPath: configPath, SafeMode: safeMode, Bundled: bundled, BundledDigest: buildinfo.BundledIndex, Logs: logs, Program: startedProgram, ProgramFile: startedProgramFile})
	if err != nil {
		if ln != nil {
			ln.Close()
		}
		var inUse *cred.InUseError
		if errors.As(err, &inUse) {
			return false, alreadyRuns(configPath, byRule, err)
		}
		var store *cred.OpenError
		var config *core.ConfigError
		if !safeMode && !errors.As(err, &store) && !errors.As(err, &config) {
			err = fmt.Errorf("%w (start with -safe-mode to run without extensions)", err)
		}
		if errors.As(err, &config) && core.HasLastGood(configPath) {
			repair := "pluxy repair"
			if !byRule {
				repair += " --config " + quoteArg(configPath)
			}
			err = fmt.Errorf("%w. To put back the last settings that worked: %s", err, repair)
		}
		return false, err
	}
	stopCore := sync.OnceFunc(c.Stop)
	defer stopCore()
	c.SetInheritedListen(listenFD >= 0 && !o.ownsListenFD)
	cfg := c.Config()
	if safeMode {
		log.Print("safe mode: no extension runs")
	}
	for _, e := range c.Status().Extensions {
		if e.State == host.StateIdle {
			log.Printf("extension %s %s ready; it starts when a request needs it", e.ID, e.Version)
		} else {
			log.Printf("extension %s %s started", e.ID, e.Version)
		}
	}

	if ln == nil {
		addr := listenAddress(cfg.Listen, o.listen)
		if ln, err = listenAgain(o.kept, addr); err != nil {
			if core.PortInUse(err) {
				err = portTaken(&invocation{ctx: context.Background(), getenv: os.Getenv}, configPath, addr, "start pluxy again", err)
			}
			return false, err
		}
	}
	c.SetListenAddr(ln.Addr().String())
	if listenFD < 0 {
		c.SetListenWanted(listenAddress(cfg.Listen, o.listen))
	}
	pagesLn, err := net.Listen("tcp", cfg.ExtensionPages.Listen)
	if err != nil {
		ln.Close()
		return false, fmt.Errorf("extension_pages.listen: %w", err)
	}
	c.SetPagesPort(pagesLn.Addr().(*net.TCPAddr).Port)
	mux := http.NewServeMux()
	mgmt := c.Management()
	mux.Handle(core.ManagementPrefix, mgmt)
	mux.Handle(link.Prefix, c.LinkHandler(mgmt))
	mux.HandleFunc("GET "+link.WellKnown, c.ServeDescriptor)
	assets := panel.Assets()
	if !panel.Built(assets) {
		log.Print("warning: this core was built without its panel (go generate ./internal/panel builds it)")
	}
	ui := panel.Handler(assets, func(r *http.Request) string {
		origin, _ := c.PagesOrigin(r.Host)
		return origin
	})
	mux.Handle(strings.TrimSuffix(panel.Prefix, "/"), ui)
	mux.Handle(panel.Prefix, ui)
	mux.Handle("GET /{$}", http.RedirectHandler(panel.Prefix, http.StatusFound))
	mux.Handle("/", c.ProvesLocalKey(server.NewHandler(c, c.Bindings())))
	tlsConfig, err := cfg.TLSConfig()
	if err != nil {
		ln.Close()
		pagesLn.Close()
		return false, err
	}
	srv := newHTTPServer(server.WithClientIP(c.Config, mux))
	srv.TLSConfig = tlsConfig
	srv.RegisterOnShutdown(c.Events().Close)
	pagesSrv := newHTTPServer(pages.Handler(c.PagesFolder))
	scheme := "http"
	if tlsConfig != nil {
		scheme = "https"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, stopWatching := stopWhenServiceGone(ctx, configPath, logs)
	defer stopWatching()
	if watch > 0 {
		go c.Watch(ctx, watch)
	}
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer func() {
		signal.Stop(hup)
		close(hup)
	}()
	go func() {
		for range hup {
			_ = c.Reload("SIGHUP")
		}
	}()

	configuredListen := listenAddress(cfg.Listen, o.listen)
	if listenFD >= 0 {
		configuredListen = ""
	}
	fmt.Fprintf(os.Stderr, "pluxy: %s\n", listeningLine(scheme, configuredListen, ln.Addr().String()))
	if note := everyAddressLine(scheme, ln.Addr().String()); note != "" {
		fmt.Fprintf(os.Stderr, "pluxy: %s\n", note)
	}
	fmt.Fprintf(os.Stderr, "pluxy: %s\n", extensionPagesLine(cfg.ExtensionPages.Listen, pagesLn.Addr().String()))
	if listenFD < 0 && c.Status().FirstRun {
		if local, err := server.LocalURL(ln.Addr().String(), tlsConfig != nil); err == nil {
			configArg := configPath
			if byRule {
				configArg = ""
			}
			if firstKey != "" && stderrIsTerminal(os.Stderr) {
				for _, line := range firstKeyLines(panel.Built(assets), local, setupTarget(local, configArg, cfg.Listen, o.listen.portSet), firstKey) {
					fmt.Fprintf(os.Stderr, "pluxy: %s\n", line)
				}
			} else {
				fmt.Fprintf(os.Stderr, "pluxy: %s\n", setupStartLine(panel.Built(assets), local, configArg, cfg.Listen, o.listen.portSet))
			}
			if panel.Built(assets) {
				abs, err := filepath.Abs(configPath)
				if err != nil {
					abs = configPath
				}
				if line := otherComputerLine(ln.Addr().String(), cfg.ManagementAllowRemote, abs, tlsConfig != nil); line != "" {
					fmt.Fprintf(os.Stderr, "pluxy: %s\n", line)
				}
			}
		}
	}

	errc := make(chan error, 2)
	listeners := newListenerSet(srv, tlsConfig != nil, errc)
	listeners.serve(ln)
	c.SetListeners(listeners)
	o.trial.serving(ln.Addr().String(), tlsConfig != nil)
	c.SetCanRestart(listenFD < 0 || o.ownsListenFD)
	if listenFD < 0 || o.ownsListenFD {
		go reportStartsWithComputer(ctx, c, os.Getenv, absPath(configPath))
	}
	if len(tries) > 0 {
		go tryOnStart(ctx, c, tries)
	}
	go func() { errc <- pagesSrv.Serve(pagesLn) }()
	drain := 10 * time.Second
	stopAsked := false
	quiet := func() bool {
		if !waitQuiet(ctx, c, restartQuietWait) {
			stopAsked = ctx.Err() == nil
			return false
		}
		drain = restartDrain
		return true
	}
	var update *restartPlan
	updateTo := func(r core.Restart) {
		kept := listeners.keep(listeners.listener(c.ListenAddr(), ln))
		update = planRestart(r, *o, kept)
		if r.Exit && kept != nil {
			kept.Close()
		}
	}
	select {
	case err := <-errc:
		return false, err
	case <-c.StopAsked():
		log.Print("stop asked for through the management API")
		stopAsked = true
	case <-c.RestartAsked():
		log.Print("restart asked for through the management API")
		restart = c.RestartMoves() || quiet()
	case <-ctx.Done():
	case r := <-c.UpdateRestartAsked():
		if quiet() {
			updateTo(r)
		} else {
			log.Print("pluxy runs the new version when it starts again")
		}
	}
	if restart {
		select {
		case r := <-c.UpdateRestartAsked():
			restart = false
			updateTo(r)
		default:
			if r, ok := c.RestartIntoReplaced(); !ok {
				o.kept = listeners.keep(listeners.listener(c.ListenAddr(), ln))
			} else if restart = false; c.RestartMoves() {
				update = planRestart(r, *o, nil)
			} else {
				updateTo(r)
			}
		}
	}
	if !restart {
		o.trial.stopped()
	}
	log.Print("shutting down")
	if stopAsked {
		waitIdle(c, drain)
		stopCore()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), drain)
	defer cancel()
	_ = pagesSrv.Shutdown(shutdownCtx)
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return false, err
	}
	srv.Close()
	pagesSrv.Close()
	if update != nil {
		return false, update
	}
	if restart && ctx.Err() != nil {
		o.trial.stopped()
		return false, nil
	}
	return restart, nil
}
