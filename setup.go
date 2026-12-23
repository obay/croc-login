package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// deployFiles are the units and the nginx site as documented and packaged.
// setup fills in the values; it has no templates of its own.
//
//go:embed deploy/*.service deploy/croc.conf deploy/homebrew/*.service
var deployFiles embed.FS

const (
	minPassword  = 12
	programDir   = "/opt/croc"
	passwordFile = programDir + "/password"
	tlsCert      = programDir + "/tls/cert.pem"
	tlsKey       = programDir + "/tls/key.pem"
	brewPrefix   = "/home/linuxbrew/.linuxbrew"
	unitDir      = "/etc/systemd/system"
	packagedUnit = "/usr/lib/systemd/system/croc-login.service"
	loginDropIn  = unitDir + "/croc-login.service.d/10-setup.conf"
	nginxSite    = "/etc/nginx/conf.d/croc.conf"

	// The example values in deploy/.
	exampleSite  = "files.example.com"
	exampleRelay = "10.0.0.5"
	exampleUser  = "LOGIN_USER=ada"
)

var (
	services = []string{"croc-relay", "croc-web", "croc-login"}
	siteName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	userName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+-]{0,63}$`)
)

type setup struct {
	site, relay, user string

	root string // "" on a server, a temporary directory in the tests
	self string // the running croc-login, symbolic links resolved
	out  io.Writer
	run  func(name string, args ...string) (string, error)
}

const setupUsage = `Usage: sudo croc-login setup --site <hostname> --relay <address> --user <username>

Writes the croc-relay, croc-web and croc-login services and the nginx site,
creates the password if there is none, and enables and starts everything.
Before you run it, install croc, croc-web and nginx, and put the TLS
certificate and key in /opt/croc/tls/ as cert.pem and key.pem.

`

func parseSetup(args []string, out io.Writer) (*setup, error) {
	s := &setup{out: out, run: runCommand}
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.Usage = func() {
		fmt.Fprint(out, setupUsage)
		flags.PrintDefaults()
	}
	flags.StringVar(&s.site, "site", "", "hostname people open in the browser, such as files.example.com")
	flags.StringVar(&s.relay, "relay", "", "this server's private IPv4 address, for the relay, such as 10.0.0.5")
	flags.StringVar(&s.user, "user", "", "username for the sign-in page, such as ada")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if flags.NArg() > 0 {
		return nil, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	s.site = strings.ToLower(s.site)
	if len(s.site) > 253 || !siteName.MatchString(s.site) {
		return nil, fmt.Errorf("--site must be a hostname such as files.example.com, without https:// or a port, not %q", s.site)
	}
	if addr, err := netip.ParseAddr(s.relay); err != nil || !addr.Is4() || addr.IsUnspecified() {
		return nil, fmt.Errorf("--relay must be one IPv4 address of this server such as 10.0.0.5, without a port, not %q", s.relay)
	}
	if !userName.MatchString(s.user) {
		return nil, fmt.Errorf("--user must be letters, digits and . _ @ + - only, not %q", s.user)
	}
	return s, nil
}

func runSetup(args []string) error {
	s, err := parseSetup(args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	s.out = os.Stdout
	if runtime.GOOS != "linux" {
		return errors.New("setup runs on the Linux server, with systemd and nginx")
	}
	if os.Geteuid() != 0 {
		return errors.New("setup writes system services: run it with sudo")
	}
	for _, program := range []string{"systemctl", "nginx"} {
		if _, err := exec.LookPath(program); err != nil {
			return fmt.Errorf("%s is not installed", program)
		}
	}
	if s.self, err = os.Executable(); err != nil {
		return err
	}
	if s.self, err = filepath.EvalSymlinks(s.self); err != nil {
		return err
	}
	if !localAddress(s.relay) {
		return fmt.Errorf("%s is not an address of this server, so the relay cannot listen on it", s.relay)
	}
	if err := s.apply(); err != nil {
		return err
	}
	if err := s.check(); err != nil {
		return err
	}
	fmt.Fprintf(s.out, `
Done. Open https://%s/ and sign in as %s. To receive a file:
  CROC_SECRET="<code words>" croc --relay %s:9009
`, s.site, s.user, s.relay)
	return nil
}

func (s *setup) path(p string) string { return filepath.Join(s.root, p) }

func (s *setup) exists(p string) bool {
	info, err := os.Stat(s.path(p))
	return err == nil && !info.IsDir()
}

// source returns the file from deploy/ with the values filled in.
func (s *setup) source(name string) ([]byte, error) {
	content, err := deployFiles.ReadFile("deploy/" + name)
	if err != nil {
		return nil, err
	}
	return []byte(strings.NewReplacer(exampleSite, s.site, exampleRelay, s.relay,
		exampleUser, "LOGIN_USER="+s.user).Replace(string(content))), nil
}

type setupFile struct {
	path    string
	content []byte
}

// files picks the units that match how the programs are installed. It only
// reads, so a missing program is reported before anything is changed.
func (s *setup) files() ([]setupFile, error) {
	brewed := strings.HasPrefix(s.self, brewPrefix+"/")
	if !brewed && s.self != programDir+"/croc-login" {
		return nil, fmt.Errorf("croc-login runs from %s, where its service could not start it; install it as %s/croc-login or with Homebrew", s.self, programDir)
	}

	relay := ""
	hasCroc, hasBrewCroc := s.exists(programDir+"/croc"), s.exists(brewPrefix+"/bin/croc")
	switch {
	case hasBrewCroc && (brewed || !hasCroc):
		relay = "homebrew/croc-relay.service"
	case hasCroc:
		relay = "croc-relay.service"
	default:
		return nil, fmt.Errorf("croc is not installed: put it in %s/croc or run brew install croc", programDir)
	}
	if !s.exists(programDir + "/croc-web") {
		return nil, fmt.Errorf("croc-web is not installed: put it in %s/croc-web", programDir)
	}
	for _, p := range []string{tlsCert, tlsKey} {
		if !s.exists(p) {
			return nil, fmt.Errorf("%s is missing: put the TLS certificate and key for %s there, or link to them", p, s.site)
		}
	}

	sources := [][2]string{
		{unitDir + "/croc-relay.service", relay},
		{unitDir + "/croc-web.service", "croc-web.service"},
	}
	var files []setupFile
	loginUnit := unitDir + "/croc-login.service"
	switch {
	case brewed:
		sources = append(sources, [2]string{loginUnit, "homebrew/croc-login.service"})
	case s.exists(packagedUnit) && !s.exists(loginUnit):
		// The .deb or .rpm owns the unit and updates it; add only the username.
		files = append(files, setupFile{loginDropIn, []byte("[Service]\nEnvironment=LOGIN_USER=" + s.user + "\n")})
	default:
		sources = append(sources, [2]string{loginUnit, "croc-login.service"})
	}
	sources = append(sources, [2]string{nginxSite, "croc.conf"})
	for _, f := range sources {
		content, err := s.source(f[1])
		if err != nil {
			return nil, err
		}
		files = append(files, setupFile{f[0], content})
	}
	return files, nil
}

func (s *setup) apply() error {
	files, err := s.files()
	if err != nil {
		return err
	}
	if err := s.password(); err != nil {
		return err
	}
	siteBefore, err := os.ReadFile(s.path(nginxSite))
	hadSite := err == nil
	for _, f := range files {
		if err := s.write(f); err != nil {
			return err
		}
	}

	if _, err := s.run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	// Another drop-in, such as one from "systemctl edit", wins over the unit.
	env, err := s.run("systemctl", "show", "--property=Environment", "--value", "croc-login")
	if err != nil {
		return err
	}
	user := ""
	for _, v := range strings.Fields(env) {
		if name, value, _ := strings.Cut(strings.Trim(v, `"`), "="); name == "LOGIN_USER" {
			user = value
		}
	}
	if user != s.user {
		return fmt.Errorf("croc-login would run with LOGIN_USER=%s, not %s: another file sets it, see systemctl cat croc-login", user, s.user)
	}

	// Check nginx before starting anything, and never leave behind a site that
	// would stop nginx at its next restart.
	if _, err := s.run("nginx", "-t"); err != nil {
		restore := os.Remove(s.path(nginxSite))
		if hadSite {
			restore = os.WriteFile(s.path(nginxSite), siteBefore, 0o644)
		}
		return errors.Join(fmt.Errorf("nginx refused the configuration, so %s was put back as it was: %w", nginxSite, err), restore)
	}
	for _, args := range [][]string{
		append([]string{"enable"}, services...),
		append([]string{"restart"}, services...),
		{"enable", "--now", "nginx"},
		{"reload", "nginx"},
	} {
		if _, err := s.run("systemctl", args...); err != nil {
			return err
		}
	}
	fmt.Fprintln(s.out, "enabled and started "+strings.Join(services, ", ")+" and nginx")
	return nil
}

// password keeps an existing password and creates one otherwise. The service
// gets it through LoadCredential, so only root ever reads the file.
func (s *setup) password() error {
	existing, err := os.ReadFile(s.path(passwordFile))
	if err == nil && len(bytes.TrimSpace(existing)) > 0 {
		if len(bytes.TrimSpace(existing)) < minPassword {
			return fmt.Errorf("the password in %s is shorter than %d characters", passwordFile, minPassword)
		}
		if err := os.Chmod(s.path(passwordFile), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(s.out, "kept the password in %s\n", passwordFile)
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	password := rand.Text()
	if err := s.replace(passwordFile, []byte(password+"\n"), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(s.out, "created the password in %s; save it in your password manager, it is not shown again:\n\n  %s\n\n", passwordFile, password)
	return nil
}

// write leaves an identical file alone and keeps a copy of a different one.
// nginx and systemd both ignore files ending in .bak.
func (s *setup) write(f setupFile) error {
	existing, err := os.ReadFile(s.path(f.path))
	if err == nil && bytes.Equal(existing, f.content) {
		fmt.Fprintf(s.out, "unchanged %s\n", f.path)
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		backup := f.path + ".bak"
		for n := 2; s.exists(backup); n++ {
			backup = fmt.Sprintf("%s.%d.bak", f.path, n)
		}
		if err := s.replace(backup, existing, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(s.out, "kept the old %s as %s\n", f.path, backup)
	}
	if err := s.replace(f.path, f.content, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(s.out, "wrote %s\n", f.path)
	return nil
}

// replace writes through a temporary file, so the file is never half written
// and never readable with a looser mode.
func (s *setup) replace(path string, content []byte, mode os.FileMode) error {
	full := s.path(path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".croc-login-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(content)
	if err := errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), full)
}

// check waits for the services to answer and confirms that a signed-out
// visitor gets nothing, over HTTPS through nginx on this server.
func (s *setup) check() error {
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		// This asks whether the site is closed, not whether the certificate is
		// trusted: the connection never leaves the server.
		TLSClientConfig: &tls.Config{ServerName: s.site, InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, "127.0.0.1:443")
		},
	}}
	probe := func() error {
		for name, addr := range map[string]string{"croc-relay": s.relay + ":9009", "croc-web": "127.0.0.1:9024"} {
			conn, err := dialer.Dial("tcp", addr)
			if err != nil {
				return fmt.Errorf("%s does not answer on %s: %w", name, addr, err)
			}
			conn.Close()
		}
		response, err := client.Get("https://" + s.site + "/config.js")
		if err != nil {
			return err
		}
		response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			return fmt.Errorf("a signed-out visitor got %d from https://%s/config.js, not 401", response.StatusCode, s.site)
		}
		return nil
	}
	var err error
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		if err = probe(); err == nil {
			fmt.Fprintln(s.out, "checked: a signed-out visitor gets 401")
			return nil
		}
	}
	return fmt.Errorf("everything is started, but the check failed: %w\nsee: journalctl -u croc-relay -u croc-web -u croc-login -u nginx", err)
}

func localAddress(address string) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if prefix, err := netip.ParsePrefix(a.String()); err == nil && prefix.Addr().String() == address {
			return true
		}
	}
	return false
}

func runCommand(name string, args ...string) (string, error) {
	output, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, bytes.TrimSpace(output))
	}
	return string(output), nil
}
