package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newTestSetup returns a setup that works on a temporary root directory with
// the given programs installed, and records commands instead of running them.
func newTestSetup(t *testing.T, self string, programs ...string) (*setup, *[]string) {
	t.Helper()
	var ran []string
	s := &setup{site: "send.example.org", relay: "10.1.2.3", user: "grace",
		root: t.TempDir(), self: self, out: &bytes.Buffer{}}
	s.run = func(name string, args ...string) (string, error) {
		ran = append(ran, strings.Join(append([]string{name}, args...), " "))
		return "LISTEN=127.0.0.1:9023 LOGIN_USER=grace", nil
	}
	for _, p := range append(programs, tlsCert, tlsKey) {
		put(t, s, p, "x")
	}
	return s, &ran
}

func put(t *testing.T, s *setup, path, content string) {
	t.Helper()
	full := s.path(path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// shipped is a file from deploy/ with the test's values in it.
func shipped(t *testing.T, path string) string {
	t.Helper()
	return strings.NewReplacer("files.example.com", "send.example.org", "10.0.0.5", "10.1.2.3",
		"LOGIN_USER=ada", "LOGIN_USER=grace").Replace(read(t, path))
}

func TestSetupWritesTheShippedFiles(t *testing.T) {
	const packaged = "/usr/lib/systemd/system/croc-login.service"
	for _, tc := range []struct {
		name, self string
		programs   []string
		want       map[string]string // installed path: file in deploy/
	}{
		{"archives", "/opt/croc/croc-login", []string{"/opt/croc/croc", "/opt/croc/croc-web"}, map[string]string{
			"croc-relay.service": "deploy/croc-relay.service",
			"croc-login.service": "deploy/croc-login.service"}},
		{"homebrew", brewPrefix + "/Caskroom/croc-login/0.3.0/croc-login", []string{brewPrefix + "/bin/croc", "/opt/croc/croc-web"}, map[string]string{
			"croc-relay.service": "deploy/homebrew/croc-relay.service",
			"croc-login.service": "deploy/homebrew/croc-login.service"}},
		{"package", "/opt/croc/croc-login", []string{"/opt/croc/croc", "/opt/croc/croc-web", packaged}, map[string]string{
			"croc-relay.service": "deploy/croc-relay.service"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ran := newTestSetup(t, tc.self, tc.programs...)
			if err := s.apply(); err != nil {
				t.Fatal(err)
			}
			tc.want["croc-web.service"] = "deploy/croc-web.service"
			for unit, source := range tc.want {
				if got := read(t, s.path("/etc/systemd/system/"+unit)); got != shipped(t, source) {
					t.Errorf("%s is not %s with the values filled in:\n%s", unit, source, got)
				}
			}
			if got := read(t, s.path("/etc/nginx/conf.d/croc.conf")); got != shipped(t, "deploy/croc.conf") {
				t.Errorf("nginx site is not deploy/croc.conf with the values filled in:\n%s", got)
			}
			// The package owns its unit: only the username is added to it.
			if tc.name == "package" {
				if _, err := os.Stat(s.path("/etc/systemd/system/croc-login.service")); !os.IsNotExist(err) {
					t.Error("the packaged unit is shadowed by a copy")
				}
				if got := read(t, s.path(loginDropIn)); got != "[Service]\nEnvironment=LOGIN_USER=grace\n" {
					t.Errorf("drop-in: %q", got)
				}
			}
			all := strings.Join(*ran, "\n")
			for _, c := range []string{"systemctl daemon-reload", "systemctl enable croc-relay croc-web croc-login",
				"systemctl restart croc-relay croc-web croc-login", "nginx -t", "systemctl enable --now nginx", "systemctl reload nginx"} {
				if !strings.Contains(all, c) {
					t.Errorf("did not run %q; ran:\n%s", c, all)
				}
			}
		})
	}
}

func TestSetupPassword(t *testing.T) {
	programs := []string{"/opt/croc/croc", "/opt/croc/croc-web"}
	s, _ := newTestSetup(t, "/opt/croc/croc-login", programs...)
	if err := s.apply(); err != nil {
		t.Fatal(err)
	}
	password := strings.TrimSpace(read(t, s.path(passwordFile)))
	info, err := os.Stat(s.path(passwordFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("password file mode", info.Mode(), err)
	}
	if len(password) < 20 || strings.Count(s.out.(*bytes.Buffer).String(), password) != 1 {
		t.Fatal("a long password must be created and printed once")
	}
	// A second run keeps the password and does not print it.
	s.out = &bytes.Buffer{}
	if err := s.apply(); err != nil {
		t.Fatal(err)
	}
	if again := strings.TrimSpace(read(t, s.path(passwordFile))); again != password {
		t.Fatal("password changed on the second run")
	}
	if strings.Contains(s.out.(*bytes.Buffer).String(), password) {
		t.Fatal("existing password printed")
	}
	// A password croc-login would refuse stops setup before it writes anything.
	s, ran := newTestSetup(t, "/opt/croc/croc-login", programs...)
	put(t, s, passwordFile, "short\n")
	if err := s.apply(); err == nil || len(*ran) != 0 {
		t.Fatal("short password accepted", err, *ran)
	}
}

func TestSetupKeepsACopyOfChangedFiles(t *testing.T) {
	s, _ := newTestSetup(t, "/opt/croc/croc-login", "/opt/croc/croc", "/opt/croc/croc-web")
	put(t, s, nginxSite, "mine")
	for range 2 { // the second run finds its own files unchanged and must keep the copy
		if err := s.apply(); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(t, s.path(nginxSite+".bak")); got != "mine" {
		t.Fatalf("copy holds %q", got)
	}
}

func TestSetupPutsTheSiteBackWhenNginxRefusesIt(t *testing.T) {
	for _, before := range []string{"", "mine"} {
		s, _ := newTestSetup(t, "/opt/croc/croc-login", "/opt/croc/croc", "/opt/croc/croc-web")
		if before != "" {
			put(t, s, nginxSite, before)
		}
		record := s.run
		s.run = func(name string, args ...string) (string, error) {
			if name == "nginx" {
				return "", errors.New("bad certificate")
			}
			return record(name, args...)
		}
		if err := s.apply(); err == nil || !strings.Contains(err.Error(), "bad certificate") {
			t.Fatal("nginx error not reported:", err)
		}
		got, err := os.ReadFile(s.path(nginxSite))
		if before == "" && !os.IsNotExist(err) || before != "" && string(got) != before {
			t.Fatalf("site after a refused config: %q, %v", got, err)
		}
	}
}

func TestSetupChangesNothingWhenSomethingIsMissing(t *testing.T) {
	for _, missing := range []string{"/opt/croc/croc", "/opt/croc/croc-web", tlsCert, tlsKey} {
		s, ran := newTestSetup(t, "/opt/croc/croc-login", "/opt/croc/croc", "/opt/croc/croc-web")
		if err := os.Remove(s.path(missing)); err != nil {
			t.Fatal(err)
		}
		if err := s.apply(); err == nil || !strings.Contains(err.Error(), filepath.Base(missing)) {
			t.Errorf("missing %s: %v", missing, err)
		}
		if _, err := os.Stat(s.path("/etc")); !os.IsNotExist(err) || len(*ran) != 0 {
			t.Errorf("missing %s: something was changed", missing)
		}
	}
	s, _ := newTestSetup(t, "/home/ada/croc-login", "/opt/croc/croc", "/opt/croc/croc-web")
	if err := s.apply(); err == nil {
		t.Error("ran from a folder the service cannot read")
	}
}

func TestSetupReportsAUserSetElsewhere(t *testing.T) {
	s, _ := newTestSetup(t, "/opt/croc/croc-login", "/opt/croc/croc", "/opt/croc/croc-web")
	s.user = "lin"
	if err := s.apply(); err == nil || !strings.Contains(err.Error(), "LOGIN_USER") {
		t.Fatal(err)
	}
}

func TestSetupOptions(t *testing.T) {
	good := []string{"--site", "files.example.com", "--relay", "10.0.0.5", "--user", "ada"}
	if s, err := parseSetup(good, &bytes.Buffer{}); err != nil || s.site != "files.example.com" || s.relay != "10.0.0.5" || s.user != "ada" {
		t.Fatal(s, err)
	}
	for _, bad := range [][]string{
		{},
		good[:4],
		append(good[:4:4], "--user", "ada lovelace"),
		append(good[:4:4], "--user", "a%h"),
		append(good[:4:4], "--user", "ada\nExecStartPre=/bin/sh"),
		{"--site", "https://files.example.com", "--relay", "10.0.0.5", "--user", "ada"},
		{"--site", "files.example.com:8443", "--relay", "10.0.0.5", "--user", "ada"},
		{"--site", "a;b", "--relay", "10.0.0.5", "--user", "ada"},
		{"--site", "files.example.com", "--relay", "10.0.0.5:9009", "--user", "ada"},
		{"--site", "files.example.com", "--relay", "relay.example.com", "--user", "ada"},
		{"--site", "files.example.com", "--relay", "0.0.0.0", "--user", "ada"},
		append(good[:6:6], "extra"),
	} {
		if _, err := parseSetup(bad, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
