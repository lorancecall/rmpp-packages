package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// fakeTablet is an SSH server in this process: answer gets each command and returns its output and exit status.
func fakeTablet(t *testing.T, answer func(cmd string) (string, uint32)) *Tablet {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		_, chans, reqs, err := ssh.NewServerConn(c, cfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for nc := range chans {
			ch, reqs, err := nc.Accept()
			if err != nil {
				return
			}
			go func() {
				for r := range reqs {
					if r.Type != "exec" {
						_ = r.Reply(false, nil)
						continue
					}
					var p struct{ Command string }
					_ = ssh.Unmarshal(r.Payload, &p)
					_ = r.Reply(true, nil)
					out, code := answer(p.Command)
					_, _ = ch.Write([]byte(out))
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{code}))
					_ = ch.Close()
				}
			}()
		}
	}()
	client, err := ssh.Dial("tcp", l.Addr().String(), &ssh.ClientConfig{User: "root", HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); l.Close() })
	return &Tablet{client: client}
}

// vellumAnswers plays `vellum list` (as filtered by the app) and `vellum info -q -r`.
func vellumAnswers(installed string, neededBy map[string]string) func(string) (string, uint32) {
	return func(cmd string) (string, uint32) {
		if strings.HasPrefix(cmd, vellumBin+" list ") {
			return strings.ReplaceAll(installed, " ", "\n") + "\n", 0
		}
		if rest, ok := strings.CutPrefix(cmd, vellumBin+" info -q -r "); ok {
			return strings.ReplaceAll(neededBy[strings.Fields(rest)[0]], " ", "\n") + "\n", 0
		}
		return "", 1
	}
}

func TestKeptPackages(t *testing.T) {
	base := "vellum-0.3.1-r0 remarkable-os-3.29.1.0-r0 rmpp-preload-0.2.1-r0"
	needs := map[string]string{
		"rmpp-lang":    "rmpp-textobj-0.2.1-r0",
		"rmpp-textobj": "rmpp-hwr-0.4.1-r0",
		"rmpp-hwr":     "rmpp-hwr-ko-0.4.0-r0",
	}
	hwr := base + " rmpp-lang-0.3.9-r0 rmpp-textobj-0.2.1-r0 rmpp-hwr-0.4.1-r0 rmpp-hwr-ko-0.4.0-r0"
	for _, c := range []struct {
		name, installed string
		removed, want   []string
		fails           bool
	}{
		{"all removed", base, []string{"rmpp-lang", "rmpp-lang-ko"}, nil, false},
		{"needed, also indirectly", hwr, []string{"rmpp-lang", "rmpp-lang-ko"},
			[]string{"rmpp-lang (rmpp-hwr, rmpp-hwr-ko, rmpp-textobj)"}, false},
		{"the reason leaves out what was unticked too", hwr, []string{"rmpp-lang", "rmpp-textobj"},
			[]string{"rmpp-lang (rmpp-hwr, rmpp-hwr-ko)", "rmpp-textobj (rmpp-hwr, rmpp-hwr-ko)"}, false},
		{"still there without a reason", base + " rmpp-bt-0.1.2-r0", []string{"rmpp-bt"}, nil, true},
		{"list cannot be read", "", []string{"rmpp-bt"}, nil, true},
		{"nothing to check", "", nil, nil, false},
	} {
		got, err := fakeTablet(t, vellumAnswers(c.installed, needs)).keptPackages(c.removed)
		if !reflect.DeepEqual(got, c.want) || (err != nil) != c.fails {
			t.Errorf("%s: got %q, error %v; want %q, fails=%v", c.name, got, err, c.want, c.fails)
		}
	}
}

// restoreNeeded, run by a real shell on a copy of the tablet's paths.
func TestRestoreNeeded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	const dropIn = "/usr/lib/systemd/system/xochitl.service.d/zz-rmpp-preload.conf"
	vellumOnly := "vellum-0.3.1-r0 aarch64 {vellum} (MIT) [installed]\nmount-utils-1.2.0-r1 aarch64 {mount-utils} (MIT) [installed]\n" +
		"rmpp-preload-0.2.1-r0 noarch {rmpp-preload} (GPL-3.0-only)\n"
	addons := vellumOnly + "rmpp-preload-0.2.1-r0 noarch {rmpp-preload} (GPL-3.0-only) [installed]\n"
	for _, c := range []struct {
		name, list    string
		dropIn, want  bool
		withoutVellum bool
	}{
		{name: "only Vellum is left", list: vellumOnly},
		{name: "add-ons after an OS update", list: addons, want: true},
		{name: "add-ons in place", list: addons, dropIn: true},
		{name: "no Vellum", withoutVellum: true},
	} {
		root := t.TempDir()
		write := func(p, text string) {
			p = filepath.Join(root, p)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if !c.withoutVellum {
			write(vellumBin, "#!/bin/sh\ncat <<'EOF'\n"+c.list+"EOF\n")
		}
		if c.dropIn {
			write(dropIn, "")
		}
		cmd := strings.NewReplacer("/home/root/", root+"/home/root/", "/usr/lib/", root+"/usr/lib/").Replace(restoreNeeded)
		if got := exec.Command("sh", "-c", cmd).Run() == nil; got != c.want {
			t.Errorf("%s: restore needed = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAddonDefaults(t *testing.T) {
	for v, want := range map[string][2]bool{"1": {true, false}, "parent": {false, true}, "0": {}, "": {}} {
		m := modFrom(parseConf("id=x\ndefault="+v), "r", "p")
		if got := [2]bool{m.Default, m.WithMod}; got != want {
			t.Errorf("default=%s: Default, WithMod = %v, want %v", v, got, want)
		}
	}
	text, err := os.ReadFile("../addons/rmpp-hwr.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range splitBlocks(string(text)) {
		if m := modFrom(parseConf(b), "r", "rmpp-hwr"); m.Default || m.WithMod != (m.ID == "rmpp-hwr-ko") {
			t.Errorf("%s: Default=%v WithMod=%v", m.ID, m.Default, m.WithMod)
		}
	}
}
