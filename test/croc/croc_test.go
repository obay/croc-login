// Package croc tests the scripts that keep the pinned croc version current.
package croc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The files that install croc at the pinned version.
var pinned = []string{"README.md", "test/packages/check.sh", "test/packages/homebrew.sh"}

// repo copies the scripts and the pinned files to a temporary directory.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range append([]string{"test/croc/version.sh", "test/croc/report.sh"}, pinned...) {
		b, err := os.ReadFile(filepath.Join("../..", f))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, f), string(b))
	}
	return dir
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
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

func version(dir string, args ...string) (string, error) {
	out, err := exec.Command("sh", append([]string{filepath.Join(dir, "test/croc/version.sh")}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func TestPinsAgree(t *testing.T) {
	if out, err := version("../.."); err != nil {
		t.Fatal(out)
	}
}

func TestVersionSetsEveryPin(t *testing.T) {
	dir := repo(t)
	if out, err := version(dir, "99.8.7"); err != nil {
		t.Fatal(out)
	}
	if out, err := version(dir); err != nil || out != "99.8.7" {
		t.Fatalf("got %q, %v", out, err)
	}
	for _, f := range pinned {
		before := strings.Split(read(t, filepath.Join("../..", f)), "\n")
		after := strings.Split(read(t, filepath.Join(dir, f)), "\n")
		if len(before) != len(after) {
			t.Fatalf("%s: the number of lines changed", f)
		}
		changed := 0
		for i := range before {
			if before[i] == after[i] {
				continue
			}
			changed++
			if !strings.HasPrefix(before[i], "CROC=") || after[i] != "CROC=99.8.7" {
				t.Errorf("%s:%d: %q became %q", f, i+1, before[i], after[i])
			}
		}
		if changed == 0 {
			t.Errorf("%s: no pin changed", f)
		}
	}
}

func TestVersionReportsPinsThatDiffer(t *testing.T) {
	dir := repo(t)
	path := filepath.Join(dir, "test/packages/check.sh")
	write(t, path, strings.Replace(read(t, path), "\nCROC=", "\nCROC=1", 1))
	if out, err := version(dir); err == nil || !strings.Contains(out, "test/packages/check.sh") {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestVersionRefusesAnythingButAVersion(t *testing.T) {
	for _, v := range []string{"v1.2.3", "1.2", "1.2.3; id", "1.2.3/e", ""} {
		dir := repo(t)
		if out, err := version(dir, v); err == nil {
			t.Errorf("%q accepted: %s", v, out)
		}
		if read(t, filepath.Join(dir, "README.md")) != read(t, "../../README.md") {
			t.Errorf("%q changed README.md", v)
		}
	}
}

func TestReport(t *testing.T) {
	for _, tc := range []struct {
		name, pinned, latest, result, open string
		want, not                          []string
	}{
		{"new release", "1.2.3", "1.2.4", "success", "",
			[]string{"issue create", "croc 1.2.4 is out, croc-login pins 1.2.3", "package tests passed", "version.sh 1.2.4"},
			[]string{"issue edit", "issue close"}},
		{"newer release while an issue is open", "1.2.3", "1.2.10", "success", "7",
			[]string{"issue edit 7", "croc 1.2.10 is out"}, []string{"issue create", "issue close"}},
		{"tests fail", "1.2.3", "1.2.4", "failure", "",
			[]string{"issue create", "did not pass"}, []string{"tests passed"}},
		{"current, issue open", "1.2.4", "1.2.4", "skipped", "7",
			[]string{"issue close 7"}, []string{"issue create", "issue edit"}},
		{"current, no issue", "1.2.4", "1.2.4", "skipped", "",
			nil, []string{"issue create", "issue edit", "issue close"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := repo(t)
			log := filepath.Join(dir, "gh.log")
			// A gh that records its arguments and answers "issue list".
			write(t, filepath.Join(dir, "bin/gh"),
				"#!/bin/sh\nprintf '%s ' \"$@\" >>\"$GH_LOG\"\n[ \"$2\" != list ] || echo \"$OPEN\"\n")
			cmd := exec.Command("sh", filepath.Join(dir, "test/croc/report.sh"), tc.pinned, tc.latest, tc.result)
			cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"),
				"GH_LOG="+log, "OPEN="+tc.open, "RUN_URL=https://example.com/run")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			got := read(t, log)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, n := range tc.not {
				if strings.Contains(got, n) {
					t.Errorf("unexpected %q in:\n%s", n, got)
				}
			}
		})
	}
}
