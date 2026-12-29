package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App is bound to the frontend: every exported method is callable from JavaScript.
type App struct {
	ctx    context.Context
	mu     sync.Mutex
	tablet *Tablet
	mods   []Mod
}

func NewApp() *App { return &App{} }

func (a *App) startup(ctx context.Context) { a.ctx = ctx }

func (a *App) shutdown(context.Context) { a.tablet.Close() }

// log sends a line to the progress view.
func (a *App) log(line string) { runtime.EventsEmit(a.ctx, "log", line) }

// step sends a step heading (a message key the frontend translates, plus an optional detail).
func (a *App) step(key, detail string) { runtime.EventsEmit(a.ctx, "step", key, detail) }

// CatalogResult is what Catalog returns.
type CatalogResult struct {
	Mods     []Mod    `json:"mods"`
	Warnings []string `json:"warnings"`
}

// Catalog loads the list of mods and add-ons (online).
func (a *App) Catalog() (CatalogResult, error) {
	mods, warn, err := loadCatalog()
	if err != nil {
		return CatalogResult{}, err
	}
	a.mu.Lock()
	a.mods = mods
	a.mu.Unlock()
	return CatalogResult{Mods: mods, Warnings: warn}, nil
}

// ConnectResult tells the frontend whether the root password is needed.
type ConnectResult struct {
	NeedPassword bool     `json:"needPassword"`
	Installed    []string `json:"installed"` // mod ids
	Vellum       bool     `json:"vellum"`
	NeedsRestore bool     `json:"needsRestore"` // rmpp add-ons installed but the OS update removed their files
	Model        string   `json:"model"`
	Manual       []string `json:"manual"` // mod ids whose files are on the tablet without the Vellum package
	Auth         string   `json:"auth"`   // "key" or "password"
	KeyPath      string   `json:"keyPath"`
}

// DefaultKeyPath is the key the app (and the install scripts) use unless Advanced names another.
func (a *App) DefaultKeyPath() string { return keyPath() }

// PickKeyFile opens a file dialog in ~/.ssh for a private key; "" when cancelled.
func (a *App) PickKeyFile() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "SSH private key", DefaultDirectory: filepath.Dir(keyPath()), ShowHiddenFiles: true,
	})
}

// Connect logs in (password only the first time, unless Advanced says otherwise) and reads what is installed.
func (a *App) Connect(host, password string, opts ConnectOptions) (ConnectResult, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		host = "10.11.99.1"
	}
	opts.KeyPath = strings.TrimSpace(opts.KeyPath)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tablet.Close()
	a.tablet = nil
	t, auth, needPw, err := connect(host, password, opts)
	if needPw && err == nil {
		return ConnectResult{NeedPassword: true}, nil
	}
	if err != nil {
		return ConnectResult{NeedPassword: needPw}, err
	}
	a.tablet = t
	r, err := a.status()
	r.Auth = auth
	if auth == "key" {
		r.KeyPath = opts.KeyPath
		if r.KeyPath == "" {
			r.KeyPath = keyPath()
		}
	}
	return r, err
}

// Refresh reads the tablet state again.
func (a *App) Refresh() (ConnectResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tablet == nil {
		return ConnectResult{}, errors.New("not connected")
	}
	return a.status()
}

var pkgVersion = regexp.MustCompile(`-[0-9][^-]*-r[0-9]+$`)

// installed lists the installed Vellum packages (names without version).
func (t *Tablet) installed() map[string]bool {
	set := map[string]bool{}
	out, _ := t.run(vellumBin+" list 2>/dev/null | grep -F '[installed]' | cut -d' ' -f1", nil, nil)
	for _, l := range strings.Fields(out) {
		set[pkgVersion.ReplaceAllString(l, "")] = true
	}
	return set
}

func (a *App) status() (ConnectResult, error) {
	t := a.tablet
	r := ConnectResult{}
	r.Vellum = t.ok("[ -x /home/root/.vellum/bin/vellum ]")
	installed := map[string]bool{}
	if r.Vellum {
		installed = t.installed()
	}
	for i := range a.mods {
		m := &a.mods[i]
		if m.Type == "vellum" {
			m.Installed = installed[m.Package]
		} else if m.Check != "" {
			m.Installed = t.ok(m.Check)
		}
		if m.Installed {
			r.Installed = append(r.Installed, m.ID)
		}
	}
	// rmpp add-ons copied by hand (developer builds) load from /usr/lib/rmpp-preload.d/NN-<package>.so but are not
	// Vellum packages: mark them, so the list does not claim they are missing. Installing takes them over.
	if out, err := t.run("ls "+preloadDir+"/ "+rmppPreloadDir+"/ 2>/dev/null", nil, nil); err == nil {
		links := strings.Fields(out)
		for _, m := range a.mods {
			if m.Installed || m.Type != "vellum" || m.Package == "" || m.Parent != "" {
				continue
			}
			for _, l := range links {
				if strings.HasSuffix(l, "-"+m.Package+".so") {
					r.Manual = append(r.Manual, m.ID)
					break
				}
			}
		}
	}
	r.NeedsRestore = t.ok(restoreNeeded)
	if out, err := t.run("grep -hm1 '^IMG_VERSION=' /usr/share/remarkable/update.conf /etc/os-release 2>/dev/null | cut -d= -f2 | tr -d '\"'", nil, nil); err == nil {
		if v := strings.TrimSpace(out); v != "" {
			r.Model = "OS " + v
		}
	}
	return r, nil
}

// Install installs the chosen mods (ids from the catalog), in the same steps as install-rmpp.sh.
func (a *App) Install(ids []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.tablet
	if t == nil {
		return errors.New("not connected")
	}
	byID := map[string]Mod{}
	for _, m := range a.mods {
		byID[m.ID] = m
	}
	var packages []string
	var releases []Mod
	add := func(p string) {
		for _, q := range packages {
			if q == p {
				return
			}
		}
		packages = append(packages, p)
	}
	for _, id := range ids {
		m, ok := byID[id]
		if !ok {
			return fmt.Errorf("not in the catalog: %s", id)
		}
		if m.Type == "vellum" {
			add(m.Package)
		} else {
			releases = append(releases, m)
		}
		for _, d := range m.Needs {
			add(d)
		}
	}

	// 1. Vellum, its bootstrap checked against the hash in Vellum's README.
	if !t.ok("[ -x /home/root/.vellum/bin/vellum ]") {
		a.step("vellum", "")
		boot, err := fetch(bootstrapURL)
		if err != nil {
			return err
		}
		readme, err := fetch(vellumREADME)
		if err != nil {
			return err
		}
		m := regexp.MustCompile(`echo "([0-9a-f]{64})  bootstrap\.sh"`).FindSubmatch(readme)
		sum := sha256.Sum256(boot)
		got := hex.EncodeToString(sum[:])
		if m == nil || string(m[1]) != got {
			return fmt.Errorf("Vellum bootstrap checksum mismatch (%s)", got)
		}
		if _, err := t.run("cat > /tmp/vellum-bootstrap.sh && sh /tmp/vellum-bootstrap.sh; r=$?; rm -f /tmp/vellum-bootstrap.sh; exit $r",
			bytes.NewReader(boot), a.log); err != nil {
			return fmt.Errorf("Vellum installation failed: %w", err)
		}
	}

	// 2. This package repository and its signing key (downloaded here: the tablet needs no TLS certificates).
	a.step("repo", "")
	key, err := fetch(repoURL + "/lorancecall-rmpp.rsa.pub")
	if err != nil {
		return err
	}
	if _, err := t.run("cat > /home/root/.vellum/etc/apk/keys/lorancecall-rmpp.rsa.pub", bytes.NewReader(key), a.log); err != nil {
		return err
	}
	if _, err := t.run(fmt.Sprintf("grep -qxF '%[1]s' /home/root/.vellum/etc/apk/repositories || echo '%[1]s' >> /home/root/.vellum/etc/apk/repositories", repoURL), nil, a.log); err != nil {
		return err
	}

	// 3. Vellum packages, then release mods. The tablet's screen restarts once or twice.
	if len(packages) > 0 {
		a.step("installing", strings.Join(packages, " "))
		if _, err := t.run("/home/root/.vellum/bin/vellum update && /home/root/.vellum/bin/vellum add "+strings.Join(packages, " "), nil, a.log); err != nil {
			return fmt.Errorf("installation failed: %w", err)
		}
	}
	for _, m := range releases {
		a.step("release", m.ID)
		dir := "/home/root/.cache/rmpp-mods/" + m.ID
		if _, err := t.run("rm -rf "+dir+" && mkdir -p "+dir, nil, a.log); err != nil {
			return err
		}
		for _, asset := range m.Assets {
			data, err := fetch("https://github.com/" + m.Repo + "/releases/latest/download/" + asset)
			if err != nil {
				return fmt.Errorf("could not download %s: %w", asset, err)
			}
			if _, err := t.run("cat > "+dir+"/"+asset, bytes.NewReader(data), nil); err != nil {
				return err
			}
		}
		if _, err := t.run("cd "+dir+" && sh rmpp-install.sh; r=$?; cd / && rm -rf "+dir+"; exit $r", nil, a.log); err != nil {
			return fmt.Errorf("installation failed (%s): %w", m.ID, err)
		}
	}

	// 4. After a reMarkable OS update the files in the root file system are gone: restore them.
	if t.ok(restoreNeeded) {
		if err := a.reenable(); err != nil {
			return err
		}
	}
	a.step("done", "")
	return nil
}

// Restore runs `vellum reenable` (after a reMarkable OS update).
func (a *App) Restore() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tablet == nil {
		return errors.New("not connected")
	}
	if err := a.reenable(); err != nil {
		return err
	}
	a.step("done", "")
	return nil
}

func (a *App) reenable() error {
	a.step("reenable", "")
	if _, err := a.tablet.run("/home/root/.vellum/bin/vellum reenable", nil, a.log); err != nil {
		return fmt.Errorf("vellum reenable failed: %w", err)
	}
	return nil
}

// Remove removes Vellum packages of the given mod ids (`vellum del`).
func (a *App) Remove(ids []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tablet == nil {
		return errors.New("not connected")
	}
	var pkgs []string
	for _, m := range a.mods {
		for _, id := range ids {
			if m.ID == id && m.Type == "vellum" && m.Package != "" {
				pkgs = append(pkgs, m.Package)
			}
		}
	}
	if len(pkgs) == 0 {
		return errors.New("nothing to remove (only Vellum packages can be removed here)")
	}
	a.step("removing", strings.Join(pkgs, " "))
	if _, err := a.tablet.run("/home/root/.vellum/bin/vellum del "+strings.Join(pkgs, " "), nil, a.log); err != nil {
		return fmt.Errorf("removal failed: %w", err)
	}
	return a.removed(pkgs)
}

// removed ends a removal of pkgs: "done", or which of them stayed and the packages that need them.
func (a *App) removed(pkgs []string) error {
	kept, err := a.tablet.keptPackages(pkgs)
	if err != nil {
		return err
	}
	if len(kept) > 0 {
		a.step("done_kept", strings.Join(kept, "; "))
	} else {
		a.step("done", "")
	}
	return nil
}

// keptPackages checks a removal: `vellum del` exits 0 when it leaves a package that another one needs. Each entry is
// "package (packages that need it, directly or not)", without those that were to be removed as well.
func (t *Tablet) keptPackages(removed []string) ([]string, error) {
	if len(removed) == 0 {
		return nil, nil
	}
	installed := t.installed()
	if len(installed) == 0 { // Vellum lists at least itself
		return nil, errors.New("could not read the installed packages after the removal")
	}
	asked := map[string]bool{}
	for _, p := range removed {
		asked[p] = true
	}
	var kept []string
	for _, p := range removed {
		if !installed[p] {
			continue
		}
		var needed []string
		seen := map[string]bool{p: true}
		for queue := []string{p}; len(queue) > 0; queue = queue[1:] {
			out, _ := t.run(vellumBin+" info -q -r "+queue[0]+" 2>/dev/null", nil, nil)
			for _, l := range strings.Fields(out) {
				n := pkgVersion.ReplaceAllString(l, "")
				if seen[n] || !installed[n] {
					continue
				}
				seen[n] = true
				queue = append(queue, n)
				if !asked[n] {
					needed = append(needed, n)
				}
			}
		}
		if len(needed) == 0 {
			return nil, fmt.Errorf("%s is still installed (see the details)", p)
		}
		sort.Strings(needed)
		kept = append(kept, p+" ("+strings.Join(needed, ", ")+")")
	}
	return kept, nil
}
