package main

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	theDMG   = "Spiffa_0.3.0_universal.dmg"
	theSetup = "Spiffa_0.3.0_x64-setup.exe"
)

// wantWrong checks that verify finds exactly the problems want names, a
// piece of each, in a release that edit broke.
func wantWrong(t *testing.T, edit func(*fakeDist), want ...string) {
	t.Helper()
	got := verify(writeDist(t, "0.3.0", edit))
	for _, w := range want {
		if !strings.Contains(errors.Join(got...).Error(), w) {
			t.Errorf("verify found\n%v\nwant %q", errors.Join(got...), w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("verify found %d problems:\n%v\nwant %d", len(got), errors.Join(got...), len(want))
	}
}

func TestVerifyAcceptsGoodFiles(t *testing.T) {
	o := writeDist(t, "0.3.0", nil)
	if wrong := verify(o); len(wrong) != 0 {
		t.Errorf("verify found %v", wrong)
	}
	// each alone, as the workflow runs them: one needs nothing of the other
	onlyCLI, onlyDir := o, o
	onlyCLI.Dir = ""
	onlyDir.CLIDir, onlyDir.Page, onlyDir.Lock = "", "", ""
	for _, o := range []verifyOptions{onlyCLI, onlyDir} {
		if wrong := verify(o); len(wrong) != 0 {
			t.Errorf("verify of one folder found %v", wrong)
		}
	}
}

func TestVerifyCLINeedsEachTarget(t *testing.T) {
	wantWrong(t, func(d *fakeDist) { delete(d.cli, "spiffa-darwin-amd64") }, "spiffa-darwin-amd64 is missing")
	// this machine's own binary lies there too
	wantWrong(t, func(d *fakeDist) { d.cli["spiffa-linux-amd64"] = "x" })
}

func TestVerifyCLIBuildInfo(t *testing.T) {
	wantWrong(t, func(d *fakeDist) { d.built["spiffa-darwin-amd64"] = builtFor("darwin", "arm64") },
		"spiffa-darwin-amd64 is built for darwin/arm64")
	wantWrong(t, func(d *fakeDist) { d.built["spiffa-darwin-arm64"].Settings[1].Value = "1" },
		"spiffa-darwin-arm64 was built with CGO_ENABLED=1")
	wantWrong(t, func(d *fakeDist) { d.built["spiffa-windows-amd64.exe"] = nil },
		"spiffa-windows-amd64.exe: no Go build info")
}

func TestVerifyCLIEmbedsPage(t *testing.T) {
	without := func(name, what string) func(*fakeDist) {
		return func(d *fakeDist) { d.cli[name] = strings.ReplaceAll(d.cli[name], what, "") }
	}
	wantWrong(t, without("spiffa-darwin-arm64", "<!doctype html><title>the page</title>"),
		"spiffa-darwin-arm64 does not embed web/dist/index.html")
	wantWrong(t, without("spiffa-windows-amd64.exe", `{"name":"the tools' packages"}`),
		"spiffa-windows-amd64.exe does not embed derive/package-lock.json")
	// every binary holds an empty page
	wantWrong(t, func(d *fakeDist) { d.page = "" }, "index.html is empty")

	o := writeDist(t, "0.3.0", nil)
	o.Page = filepath.Join(t.TempDir(), "index.html")
	if wrong := verify(o); len(wrong) != 1 || !strings.Contains(wrong[0].Error(), "index.html") {
		t.Errorf("verify without a page found %v, want that it is not there", wrong)
	}
}

// What Go writes into a program built as make dist builds it.
func TestVerifyReadsRealBuildInfo(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"go.mod": "module x\n", "main.go": "package main\n\nfunc main() {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	program := filepath.Join(dir, "x.exe")
	cmd := exec.Command("go", "build", "-trimpath", "-o", program, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	info, err := buildinfo.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	if b := builtAs(info); b != (build{"windows", "amd64", "0"}) {
		t.Errorf("the program is built as %+v, want windows, amd64, without cgo", b)
	}
}

func TestVerifyReleaseFolder(t *testing.T) {
	// what is wrong with a file is wrong with its line in SHA256SUMS too
	wantWrong(t, func(d *fakeDist) { delete(d.release, theDMG) },
		theDMG+" is missing", "SHA256SUMS lists "+theDMG+", which is not there")
	wantWrong(t, func(d *fakeDist) { delete(d.release, "SHA256SUMS") }, "SHA256SUMS is missing")
	wantWrong(t, func(d *fakeDist) { d.release["spiffa_0.3.0_linux_amd64.tar.gz"] = "x" },
		"unexpected file spiffa_0.3.0_linux_amd64.tar.gz")
	replace := func(name, content string) func(*fakeDist) {
		return func(d *fakeDist) {
			d.release["SHA256SUMS"] = strings.Replace(d.release["SHA256SUMS"], sumLine(d.release[name], name), sumLine(content, name), 1)
			d.release[name] = content
		}
	}
	wantWrong(t, replace(theSetup, ""), theSetup+" is empty")
	wantWrong(t, replace(theSetup, "ELF"), theSetup+" is not a Windows program")
	wantWrong(t, replace(theDMG, strings.Repeat("x", 1000)), theDMG+" is not a whole disk image")
	wantWrong(t, replace(theDMG, "koly"), theDMG+" is not a whole disk image")

	o := writeDist(t, "0.2.9", nil)
	o.Version, o.CLIDir = "0.3.0", ""
	got := errors.Join(verify(o)...).Error()
	for _, want := range []string{theDMG + " is missing", theSetup + " is missing",
		"unexpected file Spiffa_0.2.9_universal.dmg", "unexpected file Spiffa_0.2.9_x64-setup.exe"} {
		if !strings.Contains(got, want) {
			t.Errorf("verify of 0.2.9's files as 0.3.0's found\n%s\nwant %q", got, want)
		}
	}

	o.Dir = filepath.Join(t.TempDir(), "none")
	if wrong := verify(o); len(wrong) != 1 {
		t.Errorf("verify of a folder that is not there found %v", wrong)
	}
}

func TestVerifyChecksums(t *testing.T) {
	sums := func(edit func(string) string) func(*fakeDist) {
		return func(d *fakeDist) { d.release["SHA256SUMS"] = edit(d.release["SHA256SUMS"]) }
	}
	wantWrong(t, func(d *fakeDist) { d.release[theSetup] += " changed" }, "SHA256SUMS: "+theSetup+" does not match")
	wantWrong(t, sums(func(s string) string { return s[:strings.Index(s, "\n")+1] }), "SHA256SUMS does not list "+theSetup)
	wantWrong(t, sums(func(s string) string { return s + sumLine("x", "other.zip") }), "SHA256SUMS lists other.zip, which is not there")
	wantWrong(t, sums(func(s string) string { return s + s[:strings.Index(s, "\n")+1] }), "SHA256SUMS lists "+theDMG+" twice")
	wantWrong(t, sums(func(s string) string { return s + "hello\n" }), `SHA256SUMS: "hello" is not a line of sha256sum's`)
}

func TestVerifyCommand(t *testing.T) {
	good := writeDist(t, "0.3.0", nil)
	bad := writeDist(t, "0.3.0", func(d *fakeDist) {
		delete(d.release, theDMG)
		d.release["spiffa.deb"] = "x"
	})
	for _, c := range []struct {
		args []string
		code int
		want []string
	}{
		{[]string{"--version", "0.3.0", "--macos", "--dir", good.Dir}, 0, nil},
		// every problem, a line each
		{[]string{"--version", "0.3.0", "--macos", "--dir", bad.Dir}, 1, []string{"release: " + theDMG + " is missing\n", "release: unexpected file spiffa.deb\n"}},
		// these are no Go programs
		{[]string{"--version", "0.3.0", "--cli", good.CLIDir, "--page", good.Page, "--lock", good.Lock}, 1,
			[]string{"release: spiffa-darwin-amd64: no Go build info", "release: spiffa-windows-amd64.exe: no Go build info"}},
		{[]string{"--version", "v0.3.0", "--dir", good.Dir}, 1, []string{"without the v"}},
		{[]string{"--version", "0.3.0"}, 2, []string{"verify needs --dir or --cli"}},
		{[]string{"--dir", good.Dir}, 2, []string{"verify needs --version"}},
	} {
		var out, errOut bytes.Buffer
		code := run(append([]string{"verify"}, c.args...), &out, &errOut)
		if code != c.code || out.Len() != 0 || c.want == nil && errOut.Len() != 0 {
			t.Errorf("verify %q = %d, %q, %q; want %d", c.args, code, out.String(), errOut.String(), c.code)
		}
		for _, want := range c.want {
			if !strings.Contains(errOut.String(), want) {
				t.Errorf("verify %q said %q, want %q", c.args, errOut.String(), want)
			}
		}
	}
}
