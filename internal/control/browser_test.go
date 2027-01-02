package control_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func browsing(preferred protocol.Permission) func(*settings.Settings) {
	return func(s *settings.Settings) { s.Browser.Use, s.Browser.Preferred = protocol.Allow, preferred }
}

func TestWhatCloudReadyHearsAboutTheBrowser(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*settings.Settings)
		lacks  string
		want   protocol.AgentBrowser
	}{
		"at first":                  {nil, "", protocol.NoAgentBrowser},
		"headless":                  {browsing(settings.Headless), "", protocol.HeadlessBrowser},
		"debugger":                  {browsing(settings.Debugger), "", protocol.DebuggerBrowser},
		"off, with a preferred one": {func(s *settings.Settings) { s.Browser.Preferred = settings.Debugger }, "", protocol.NoAgentBrowser},
		"no Chrome":                 {browsing(settings.Headless), "There is no Chrome.", protocol.MissingBrowser},
		"other": {func(s *settings.Settings) {
			browsing(settings.Other)(s)
			s.Sandbox, s.Browser.Other = protocol.SandboxOff, "Firefox at port 9222"
		}, "There is no Chrome.", protocol.OtherBrowser},
	} {
		t.Run(name, func(t *testing.T) {
			r := &trial{lacks: func(protocol.Permission) string { return test.lacks }}
			r.set(t, test.change)
			if hello := r.server.Connected(1); hello.AgentBrowser != test.want {
				t.Errorf("%q", hello.AgentBrowser)
			}
			// Turned on or off, it hears that too
			if err := r.Change("a test", func(s *settings.Settings) error {
				if s.Browser.Use == protocol.Allow {
					s.Browser.Use = protocol.Never
				} else {
					s.Browser = settings.Browser{Use: protocol.Allow, Preferred: settings.Headless}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if hello := r.server.Connected(2); (hello.AgentBrowser == protocol.NoAgentBrowser) != (test.want != protocol.NoAgentBrowser) {
				t.Errorf("%q", hello.AgentBrowser)
			}
			r.quit()
			if strings.Contains(r.log(), "9222") {
				t.Error("the text is in the log")
			}
		})
	}
}

// The mode of a Start only takes away, and what is written with it is nowhere on this computer.
func TestTheBrowserOfAStart(t *testing.T) {
	const words = "Log in at the staff entrance first."
	r := &trial{lacks: func(protocol.Permission) string { return "" }}
	r.set(t, func(s *settings.Settings) { sharing(s); browsing(settings.Debugger)(s) })
	r.server.Connected(1)
	for n, test := range []struct {
		start protocol.Start
		mode  protocol.BrowserMode
		want  protocol.Permission
	}{
		{start(1), protocol.BrowserOff, ""},
		{start(2), protocol.BrowserRead, settings.Debugger},
		{start(3), protocol.BrowserWrite, settings.Debugger},
		{ofNora(4), protocol.BrowserWrite, settings.Headless}, // never the window
	} {
		test.start.Browser = protocol.ForBrowser{Mode: test.mode, Instructions: words}
		r.server.Send(test.start)
		job := r.runner.Agent(t, n+1).Job
		if job.Browses() != test.want || job.Browser != test.start.Browser {
			t.Errorf("%s: %q %+v", job.Start, job.Browses(), job.Browser)
		}
	}
	if files := r.written("staff entrance"); files != nil {
		t.Error("it is written down: ", files)
	}
	r.quit()
	if strings.Contains(r.log(), "staff entrance") {
		t.Error("it is in the log")
	}
}

// An older CloudReady sends no mode, so nobody has a browser then, whatever the settings say.
func TestNoBrowserWithAnOlderCloudReady(t *testing.T) {
	r := &trial{lacks: func(protocol.Permission) string { return "" }}
	r.set(t, browsing(settings.Headless))
	r.server.Connected(1)
	r.server.Speaks(protocol.Browsing - 1)
	r.server.Drop()
	if hello := r.server.Connected(2); hello.AgentBrowser != "" || hello.Protocol != protocol.Browsing-1 {
		t.Errorf("%+v", hello)
	}
	r.server.Send(start(1))
	if job := r.runner.Agent(t, 1).Job; job.Browses() != "" {
		t.Errorf("%q", job.Browses())
	}
}

// A mode can't turn on what is off here.
func TestAModeOpensNothing(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	m := start(1)
	m.Browser.Mode = protocol.BrowserWrite
	r.server.Send(m)
	if job := r.runner.Agent(t, 1).Job; job.Browses() != "" || job.Settings.Browser.Use != protocol.Never {
		t.Errorf("%+v", job)
	}
}

// Where the person signed in for the agents of a product goes with the product.
func TestTheProfileGoesWithItsProduct(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	profile := r.store.BrowserOf(fake.Product.ID)
	if !strings.HasPrefix(profile, r.store.Browser()+string(filepath.Separator)) || r.store.BrowserOf("../x") == r.store.BrowserOf("x") || strings.Contains(filepath.Base(r.store.BrowserOf("../x")), "x") {
		t.Error(profile)
	}
	if err := os.MkdirAll(filepath.Join(profile, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.server.Has()
	r.server.Drop()
	fake.Eventually(t, "it is gone", func() bool { _, err := os.Stat(profile); return err != nil })
}

// One that is connected again while its last agent still ends keeps its profile: the next agent can have it open.
func TestTheProfileOfAProductThatIsBack(t *testing.T) {
	r, end := set(t, nil), make(chan struct{})
	r.server.Connected(1)
	r.server.Has(shop)
	r.runner.Before(func(ctx context.Context, _ agents.Job) error { // it takes a while to end
		<-ctx.Done()
		<-end
		return ctx.Err()
	})
	r.server.Send(start(1))
	r.states("start_1", "starting")
	profile := r.store.BrowserOf(shop.ID)
	if err := os.MkdirAll(filepath.Join(profile, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.server.Has()
	fake.Eventually(t, "it is disconnected", func() bool { return r.product(shop.ID).ID == "" })
	r.server.Has(shop)
	r.asks(1)
	r.person.Answers <- ask.Yes
	r.asks(2)
	r.person.Answers <- ask.Yes
	fake.Eventually(t, "it is connected again", func() bool { return r.product(shop.ID).ID != "" })
	close(end)
	r.states("start_1", "starting stopped")
	fake.Never(t, "the profile is deleted", func() bool { _, err := os.Stat(profile); return err != nil })
	r.server.Has()
	fake.Eventually(t, "nothing of it is left", func() bool { left, _ := os.ReadDir(r.store.Browser()); return len(left) == 0 })
}

// One that was left, because Outpost ended before it was deleted.
func TestAProfileThatWasLeft(t *testing.T) {
	r := &trial{}
	r.set(t, nil)
	r.server.Connected(1)
	left, stays := r.store.BrowserOf("prod_gone"), r.store.BrowserOf(fake.Product.ID)
	for _, profile := range []string{left, stays} {
		if err := os.MkdirAll(filepath.Join(profile, "Default"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	r.again(2)
	if _, err := os.Stat(left); err == nil {
		t.Error("it stays")
	}
	if _, err := os.Stat(stays); err != nil {
		t.Error(err)
	}
}

func TestWhatTestsLeftBehindGoesAtTheStart(t *testing.T) {
	temporary := t.TempDir()
	t.Setenv("TMPDIR", temporary)
	t.Setenv("TMP", temporary)
	for name, ago := range map[string]time.Duration{"outpost-test-1": 2 * time.Hour, "outpost-models-1": 2 * time.Hour, "outpost-test-2": time.Minute, "outpost-1": 2 * time.Hour} {
		path := filepath.Join(temporary, name)
		if err := errors.Join(os.MkdirAll(filepath.Join(path, ".git"), 0o700), os.Chtimes(path, time.Time{}, time.Now().Add(-ago))); err != nil {
			t.Fatal(err)
		}
	}
	set(t, nil)
	fake.Eventually(t, "only what nobody can need", func() bool {
		left, _ := filepath.Glob(filepath.Join(temporary, "outpost-*"))
		return len(left) == 2 && filepath.Base(left[0]) == "outpost-1" && filepath.Base(left[1]) == "outpost-test-2"
	})
}

// signedIn puts something into the profile of a product, as Chrome does, and gives the file.
func signedIn(t *testing.T, store settings.Store, product string) string {
	t.Helper()
	file := filepath.Join(store.BrowserOf(product), "Default", "Cookies")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("signed in"), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// kept puts something into each place where Outpost keeps what the agents of a product did, and gives those.
func kept(t *testing.T, store settings.Store, connection settings.ProductConnection) []string {
	t.Helper()
	files := []string{filepath.Join(store.Docker(), "images", connection.Product.ID, "v1", "layer"), store.ProductStarts(connection)}
	for _, file := range files {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("[]"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// workedOn writes a list of projects with one of each product, and workedOnly says whether one is left of this one alone.
func workedOn(t *testing.T, store settings.Store, folder string, products ...string) {
	t.Helper()
	list := ""
	for _, id := range products {
		list += fmt.Sprintf(`,{"product":%q,"path":%q,"before":[]}`, id, filepath.ToSlash(folder))
	}
	if err := os.MkdirAll(store.Folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Projects(), []byte("["+strings.TrimPrefix(list, ",")+"]"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func workedOnly(store settings.Store, product string) bool {
	data, _ := os.ReadFile(store.Projects())
	return strings.Count(string(data), `"product"`) == 1 && strings.Contains(string(data), `"`+product+`"`)
}

func isThere(path string) bool { _, err := os.Stat(path); return err == nil }

func TestTheProfileGoesWithTheKeyOfItsProduct(t *testing.T) {
	for where, disconnect := range map[string]func(*control.Control, *scopedTestProduct) error{
		"disconnected in Outpost": func(c *control.Control, p *scopedTestProduct) error { return c.DisconnectProduct(p.product.ID) },
		"disconnected in CloudReady": func(_ *control.Control, p *scopedTestProduct) error {
			p.revokeOnce.Do(func() { close(p.revoked) })
			return nil
		},
	} {
		t.Run(where, func(t *testing.T) {
			folderA, folderB := pairTestFolder(t), pairTestFolder(t)
			a, b := mockProduct("shop", "Shop", "AB3CD-EF5GH"), mockProduct("ledger", "Ledger", "JK6MN-PQ7RS")
			ready := make(chan settings.Store, 1)
			server := mockScopedServer(t, ready, a, b)
			store := settings.Store{Folder: filepath.Join(t.TempDir(), "outpost")}
			c, _, runner, _ := pairingControl(t, store, server.URL, folderA, nil, folderB)
			ready <- store
			reviewPairing(t, c, a.code, folderA)
			reviewPairing(t, c, b.code, folderB)
			waitPairing(t, c, "the local grants can be approved", func(control.State) bool {
				return lookProduct(c, a.product.ID).CanAllow && lookProduct(c, b.product.ID).CanAllow
			})
			c.SetProductAccess(a.product.ID, true)
			c.SetProductAccess(b.product.ID, true)
			scopedHello(t, a)
			scopedHello(t, b)
			sendScoped(t, a, scopedStart(a, "start_shop"))
			if err := runner.Agent(t, 1).Host.Project(folderA); err != nil {
				t.Fatal(err)
			}
			sendScoped(t, b, scopedStart(b, "start_ledger"))
			if err := runner.Agent(t, 2).Host.Project(folderB); err != nil {
				t.Fatal(err)
			}
			stays, goes := signedIn(t, store, a.product.ID), signedIn(t, store, b.product.ID)
			stay := kept(t, store, storedBinding(t, store, a.product.ID).ProductConnection)
			gone := kept(t, store, storedBinding(t, store, b.product.ID).ProductConnection)
			began, end := make(chan struct{}), make(chan struct{})
			runner.Before(func(ctx context.Context, _ agents.Job) error { // it has the browser open until it ends, which takes a while
				close(began)
				<-ctx.Done()
				<-end
				return ctx.Err()
			})
			sendScoped(t, b, scopedStart(b, "start_ledger_2"))
			<-began
			if err := disconnect(c, b); err != nil {
				t.Fatal(err)
			}
			fake.Eventually(t, "the key is gone", func() bool { return storedBinding(t, store, b.product.ID).Credential == "" })
			fake.Never(t, "the profile goes while an agent has it open", func() bool { return !isThere(goes) })
			close(end)
			fake.Eventually(t, "nothing of the profile is left", func() bool { left, _ := os.ReadDir(store.Browser()); return len(left) == 1 })
			if !isThere(stays) {
				t.Error("that of the other product is gone too")
			}
			fake.Eventually(t, "its images, starts and projects are gone", func() bool {
				return !slices.ContainsFunc(gone, isThere) && workedOnly(store, a.product.ID)
			})
			if !isThere(stay[0]) || !isThere(stay[1]) {
				t.Error("something of the other product is gone too")
			}
			if now, err := store.Load(); err != nil || now.Product(b.product.ID) != nil || now.Before(b.product.ID) != folderB {
				t.Errorf("its folder isn't suggested when it comes back: %+v %v", now.Products, err)
			}
		})
	}
}

// Versions up to 0.15.2 left the profile of a product with a key of its own, and the product in the settings.
func TestTheProfilesOfDisconnectedProductsGoAtTheStart(t *testing.T) {
	store := settings.Store{Folder: filepath.Join(t.TempDir(), "outpost")}
	folder := pairTestFolder(t)
	a := mockProduct("shop", "Shop", "AB3CD-EF5GH")
	ready := make(chan settings.Store, 1)
	server := mockScopedServer(t, ready, a)
	ready <- store
	gone, switching := protocol.Product{ID: "ledger", Name: "Ledger"}, protocol.Product{ID: "blog", Name: "Blog"}
	disconnected(t, store, server.URL, gone, folder)
	list := func(s *settings.Settings) {
		s.Products = nil
		for _, p := range []protocol.Product{gone, switching, {ID: "old", Name: "Old"}} {
			s.Products = append(s.Products, settings.Product{ID: p.ID, Name: p.Name, Folder: folder, Others: protocol.No})
		}
	}
	if _, err := store.Change(func(s *settings.Settings) error { list(s); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.StageProductMigration(server.URL, credential, folder, protocol.MigrationProduct{ID: switching.ID, Name: switching.Name, Computer: "computer_blog"}); err != nil {
		t.Fatal(err)
	}
	if err := store.LogOut(); err != nil {
		t.Fatal(err)
	}
	left, old, stays := signedIn(t, store, gone.ID), signedIn(t, store, "old"), signedIn(t, store, switching.ID)
	images := func(product string) string {
		return kept(t, store, settings.ProductConnection{Server: server.URL, Product: protocol.Product{ID: product}})[0]
	}
	oldImages, imagesStay := images("old"), images(switching.ID)
	over := kept(t, store, storedBinding(t, store, gone.ID).ProductConnection)
	workedOn(t, store, folder, "other", switching.ID)
	pairingControl(t, store, server.URL, folder, list)
	fake.Eventually(t, "those of disconnected products are gone", func() bool { return !isThere(left) && !isThere(old) })
	fake.Eventually(t, "so are their images, starts and projects", func() bool {
		return !isThere(oldImages) && !slices.ContainsFunc(over, isThere) && workedOnly(store, switching.ID)
	})
	if !isThere(stays) || !isThere(imagesStay) {
		t.Error("the profile or the images of a product whose key is being switched are gone")
	}
	now, err := store.Load()
	if err != nil || now.Product(gone.ID) != nil || now.Before(gone.ID) != folder {
		t.Errorf("a product that is disconnected keeps its folder from others: %+v %v", now.Products, err)
	}
	if now.Product("old") == nil || now.Product(switching.ID) == nil {
		t.Errorf("a product that can come back is gone: %+v", now.Products)
	}
}

// Without the keys, nobody knows which products are connected.
func TestNoProfileGoesWhileTheKeysCannotBeRead(t *testing.T) {
	r := &trial{}
	r.set(t, sam)
	r.server.Connected(1)
	file := signedIn(t, r.store, fake.Product.ID)
	if err := os.WriteFile(filepath.Join(r.store.Folder, "product-credentials"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.again(2)
	r.LogOut(func(string) error { return nil })
	r.out()
	r.quit()
	r.run()
	fake.Never(t, "it is gone", func() bool { return !isThere(file) })
}

// disconnected is a product as it is after its key was given back.
func disconnected(t *testing.T, store settings.Store, server string, product protocol.Product, folder string) {
	t.Helper()
	unlock, err := store.LockProductConnections()
	if err != nil {
		t.Fatal(err)
	}
	pending, _, err := store.StageProductConnection(server, "JK6MN-PQ7RS", product, folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := store.PromoteProductConnection(pending, protocol.PairedAs{Product: product, Computer: "computer_" + product.ID})
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, retired, err := store.RejectProductKey(binding.ProductConnection, false); err != nil || !retired {
		t.Fatal("not retired", err)
	}
}

func TestDontConnectAProductThatHadAKeyOfItsOwn(t *testing.T) {
	r := &trial{}
	r.set(t, nil)
	r.server.Connected(1)
	disconnected(t, r.store, r.server.URL, protocol.Product{ID: blog.ID, Name: blog.Name}, r.folder)
	r.again(2)
	r.server.Has(protocol.ForProduct{ID: fake.Product.ID, Name: fake.Product.Name, Others: protocol.Nobody}, blog)
	r.again(3)
	fake.Eventually(t, "the account offers it", func() bool { return len(r.Look().Open) == 1 })
	if err := r.DisconnectProduct(blog.ID); err != nil || len(r.Look().Open) > 0 {
		t.Errorf("it is still offered: %v", err)
	}
}

// A product can have had a key of its own, and be one of the account now. What the account has is known after the start.
func TestTheProfileOfAProductOfTheAccountStays(t *testing.T) {
	r := &trial{}
	r.set(t, nil)
	r.server.Connected(1)
	disconnected(t, r.store, r.server.URL, protocol.Product{ID: fake.Product.ID, Name: fake.Product.Name}, r.folder)
	disconnected(t, r.store, r.server.URL, protocol.Product{ID: blog.ID, Name: blog.Name}, r.folder)
	if _, err := r.store.Change(func(s *settings.Settings) error {
		s.Products = append(s.Products, settings.Product{ID: blog.ID, Name: blog.Name, Folder: r.folder, Others: protocol.No})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stays, goes := signedIn(t, r.store, fake.Product.ID), signedIn(t, r.store, blog.ID)
	r.again(2)
	fake.Eventually(t, "that of the other one is gone", func() bool { return !isThere(goes) })
	if !isThere(stays) {
		t.Error("it is gone")
	}
}

func TestTheProfilesGoWithTheAccount(t *testing.T) {
	r := set(t, sam)
	r.server.Connected(1)
	file := signedIn(t, r.store, fake.Product.ID)
	r.LogOut(func(string) error { return nil })
	r.out()
	fake.Eventually(t, "it is gone", func() bool { return !isThere(file) })
	if r.product(fake.Product.ID).ID == "" {
		t.Error("its folder is forgotten")
	}
}
