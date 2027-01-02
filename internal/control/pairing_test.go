package control_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

func pairingControl(t *testing.T, store settings.Store, server, folder string, configure func(*settings.Settings), moreFolders ...string) (*control.Control, settings.Store, *fake.Runner, *fake.Person) {
	t.Helper()
	if store.Folder == "" {
		store = settings.Store{Folder: filepath.Join(t.TempDir(), "outpost")}
	}
	_, err := store.Change(func(s *settings.Settings) error {
		s.Server = server
		s.Permissions.NewChat = protocol.Allow
		if configure != nil {
			configure(s)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// These pairing scenarios run an explicitly chosen Claude agent.
	if _, err := store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) {
		_, err := settings.ChangeKind(&all, protocol.ClaudeCode, settings.TurnOn)
		return all, err
	}); err != nil {
		t.Fatal(err)
	}
	runner := &fake.Runner{}
	desktop := fake.NewPerson()
	folders := append([]string{folder}, moreFolders...)
	var picking sync.Mutex
	system := map[string]protocol.System{"linux": protocol.Linux, "darwin": protocol.MacOS, "windows": protocol.Windows}
	c, err := control.New(control.Config{
		Version: "0.9.4", Computer: "Outpost pairing trial", System: system[runtime.GOOS], Store: store,
		Journal: journal.Open(store.Log()), Runner: runner, Desktop: desktop, Times: link.Usual,
		Pick: func(context.Context, string, string) (string, error) {
			picking.Lock()
			defer picking.Unlock()
			if len(folders) == 0 {
				return "", errors.New("the trial has no more folders to choose")
			}
			chosen := folders[0]
			folders = folders[1:]
			return chosen, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		c.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-finished
		if t.Failed() {
			data, _ := os.ReadFile(store.Log())
			t.Logf("Outpost log:\n%s", data)
		}
	})
	return c, store, runner, desktop
}

func reviewPairing(t *testing.T, c *control.Control, code, folder string) string {
	t.Helper()
	before := map[string]bool{}
	for _, p := range c.Look().Connections {
		before[p.ID] = p.Active
	}
	c.BeginPairing(code)
	waitPairing(t, c, "the product was reviewed", func(s control.State) bool {
		return s.Pairing.Product != "" && !s.Pairing.Busy
	})
	id := c.Look().Pairing.ID
	c.ChoosePairingFolder(id)
	waitPairing(t, c, "the selected folder was reviewed", func(s control.State) bool {
		return !s.Pairing.Busy && s.Pairing.Folder == settings.Show(folder)
	})
	c.ConnectPairing(id)
	var connected string
	waitPairing(t, c, "the product’s scoped stream connected", func(s control.State) bool {
		for _, p := range s.Connections {
			if !before[p.ID] && p.Link.State == link.Connected {
				connected = p.ID
				return true
			}
		}
		return false
	})
	return connected
}

func lookProduct(c *control.Control, id string) *control.ProductAccess {
	for _, p := range c.Look().Connections {
		if p.ID == id {
			return &p
		}
	}
	return nil
}

func approveTrialProduct(t *testing.T, c *control.Control, product, marker string) {
	t.Helper()
	p := lookProduct(c, product)
	if p == nil || p.Allowed {
		t.Fatal("product pairing granted local access")
	}
	fake.EventuallyWithin(t, 40*time.Second, "CloudReady grant and local approval marker", func() bool {
		p := lookProduct(c, product)
		_, err := os.Stat(marker)
		return p != nil && p.CanAllow && err == nil
	})
	c.SetProductAccess(product, true)
	if p := lookProduct(c, product); p == nil || !p.Allowed {
		t.Fatalf("product access did not take effect: %+v", p)
	}
}

func trialFolder(t *testing.T, folder, approval string) string {
	t.Helper()
	if !filepath.IsAbs(folder) || !filepath.IsAbs(approval) {
		t.Fatal("the trial needs an absolute product folder and approval marker")
	}
	real, err := filepath.EvalSymlinks(folder)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func waitPairing(t *testing.T, c *control.Control, what string, ready func(control.State) bool) {
	t.Helper()
	fake.EventuallyWithin(t, 20*time.Second, what, func() bool {
		now := c.Look()
		if now.Pairing.Wrong != "" {
			t.Fatalf("%s: %s", what, now.Pairing.Wrong)
		}
		return ready(now)
	})
}

// TestScopedPairingTrial exercises the native desktop controller against the isolated CloudReady trial backend.
func TestScopedPairingTrial(t *testing.T) {
	server := os.Getenv("OUTPOST_SCOPED_TRIAL_SERVER")
	if server == "" {
		t.Skip("requires an isolated CloudReady trial backend")
	}
	code, folder, approve := os.Getenv("OUTPOST_SCOPED_TRIAL_CODE"), os.Getenv("OUTPOST_SCOPED_TRIAL_FOLDER"), os.Getenv("OUTPOST_SCOPED_TRIAL_APPROVE")
	if code == "" {
		t.Fatal("the trial needs a pairing code")
	}
	folder = trialFolder(t, folder, approve)
	var store settings.Store
	persist := os.Getenv("OUTPOST_SCOPED_TRIAL_PERSIST") == "1"
	if persist {
		location := os.Getenv("OUTPOST_HOME")
		if !filepath.IsAbs(location) {
			t.Fatal("persistent pairing requires an explicit absolute OUTPOST_HOME")
		}
		store = settings.Store{Folder: location}
		if _, err := store.Load(); !errors.Is(err, settings.ErrNone) {
			t.Fatal("persistent pairing requires an unused Outpost settings folder")
		}
		if connection, err := store.ProductConnection(); err != nil || connection != nil {
			t.Fatal("persistent pairing requires unused product credential storage")
		}
		if credential, err := store.Credential(); err != nil || credential != "" {
			t.Fatal("persistent pairing requires unused account credential storage")
		}
	}
	second := os.Getenv("OUTPOST_SCOPED_TRIAL_SECOND_CODE")
	secondMarker := os.Getenv("OUTPOST_SCOPED_TRIAL_SECOND_APPROVE")
	rotationCode := os.Getenv("OUTPOST_SCOPED_TRIAL_ROTATE_CODE_FILE")
	rotationDone := os.Getenv("OUTPOST_SCOPED_TRIAL_ROTATE_DONE")
	if rotationCode != "" && (!filepath.IsAbs(rotationCode) || !filepath.IsAbs(rotationDone)) {
		t.Fatal("the rotation trial requires absolute code and completion files")
	}
	var moreFolders []string
	if second != "" {
		moreFolders = append(moreFolders, trialFolder(t, os.Getenv("OUTPOST_SCOPED_TRIAL_SECOND_FOLDER"), secondMarker))
	}
	c, store, runner, _ := pairingControl(t, store, server, folder, nil, moreFolders...)
	product := reviewPairing(t, c, code, folder)
	if credential, err := store.Credential(); err != nil || credential != "" {
		t.Fatal("product pairing created a personal login")
	}
	approveTrialProduct(t, c, product, approve)
	folders := map[string]string{product: folder}
	if second != "" {
		other := reviewPairing(t, c, second, moreFolders[0])
		if other == product {
			t.Fatal("the two pairing codes attached the same product")
		}
		approveTrialProduct(t, c, other, secondMarker)
		folders[other] = moreFolders[0]
	}
	if persist && rotationCode == "" {
		bindings, err := store.ProductBindings()
		if err != nil || len(bindings) == 0 {
			t.Fatal("the next Outpost process would have no product bindings")
		}
		for _, p := range bindings {
			if p.Credential == "" || !p.Approved {
				t.Fatal("the next Outpost process would miss a scoped credential or approval")
			}
		}
		return
	}
	fake.EventuallyWithin(t, 40*time.Second, "the agents started after local approval", func() bool { return runner.Count() == len(folders) })
	agents := make([]*fake.Agent, 0, len(folders))
	for i := range len(folders) {
		a := runner.Agent(t, i+1)
		expected := folders[a.Job.Product.ID]
		if expected == "" || a.Job.Folder != expected || a.Job.Project != expected || a.Job.Sandbox != protocol.SandboxOn {
			t.Fatal("job did not use the approved scoped folder and sandbox")
		}
		agents = append(agents, a)
	}
	if rotationCode != "" {
		var code []byte
		fake.EventuallyWithin(t, 45*time.Second, "the replacement code file", func() bool {
			code, _ = os.ReadFile(rotationCode)
			return len(code) > 0
		})
		before := storedBinding(t, store, product)
		reviewRotation(t, c, product, strings.TrimSpace(string(code)))
		waitPairing(t, c, "the replacement key was saved and connected", func(s control.State) bool {
			p := lookProduct(c, product)
			active := storedBinding(t, store, product)
			return !s.Pairing.Busy && p != nil && p.Link.State == link.Connected && active.Credential != before.Credential &&
				active.Computer == before.Computer && active.Approved
		})
		if runner.Count() != len(folders) || slices.ContainsFunc(agents, func(a *fake.Agent) bool { return a.Ctx.Err() != nil }) {
			t.Fatal("rotation restarted or stopped a job")
		}
		if err := os.WriteFile(rotationDone, []byte("rotated\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fake.EventuallyWithin(t, 25*time.Second, "CloudReady stopped the scoped jobs", func() bool {
		return !slices.ContainsFunc(agents, func(a *fake.Agent) bool { return a.Ctx.Err() == nil })
	})

}

type scopedTestProduct struct {
	product       protocol.Product
	actor         protocol.Person
	code          string
	rotation      string
	claim         protocol.Pairing
	replacement   protocol.Pairing
	active        string
	generation    chan struct{}
	recovered     chan struct{}
	recoveredOnce sync.Once
	revokeOnce    sync.Once
	offline       atomic.Bool
	tries         int
	retry         bool
	events        chan []byte
	hellos        chan protocol.Hello
	messages      chan protocol.FromComputer
	drop          chan struct{}
	revoked       chan struct{}
	streams       atomic.Int32
	liveStreams   atomic.Int32
}

func mockProduct(id, name, code string) *scopedTestProduct {
	return &scopedTestProduct{
		product: protocol.Product{ID: id, Name: name}, actor: protocol.Person{ID: "user_" + id, Name: name + " editor"}, code: code,
		events: make(chan []byte, 16), hellos: make(chan protocol.Hello, 8), messages: make(chan protocol.FromComputer, 64),
		drop: make(chan struct{}, 1), revoked: make(chan struct{}), generation: make(chan struct{}), recovered: make(chan struct{}),
	}
}

func productOnlyMessage(m protocol.FromServer) protocol.FromServer {
	switch v := m.(type) {
	case protocol.Connected:
		v.Runner = "product_connection"
		return v
	case protocol.Products:
		for i := range v.Products {
			v.Products[i].Users = []protocol.Person{}
			v.Products[i].People = 0
		}
		return v
	case protocol.Start:
		v.By = protocol.Person{ID: v.Start, Name: "Product"}
		v.Own = false
		v.Name = ""
		v.Takes = ""
		return v
	}
	return m
}

func sendScoped(t *testing.T, p *scopedTestProduct, m protocol.FromServer) {
	t.Helper()
	// Test peer follows the product-only wire contract.
	m = productOnlyMessage(m)
	data, err := protocol.Write(m, protocol.ProductOnly)
	if err != nil {
		t.Fatal(err)
	}
	p.events <- data
}

func scopedHello(t *testing.T, p *scopedTestProduct) protocol.Hello {
	t.Helper()
	select {
	case h := <-p.hellos:
		return h
	case <-time.After(15 * time.Second):
		t.Fatal("missing hello for " + p.product.ID)
		return protocol.Hello{}
	}
}

func scopedMessage[M protocol.FromComputer](t *testing.T, p *scopedTestProduct, match func(M) bool) M {
	t.Helper()
	var found M
	fake.Eventually(t, "message for "+p.product.ID, func() bool {
		select {
		case m := <-p.messages:
			found, _ = m.(M)
			value, ok := m.(M)
			return ok && match(value)
		default:
			return false
		}
	})
	return found
}

func scopedStart(p *scopedTestProduct, start string) protocol.Start {
	return protocol.Start{Start: start, Chat: "chat_" + start, Product: p.product, By: p.actor,
		Key: fake.Key, Lasts: 600_000, Agent: protocol.ClaudeCode, Browser: protocol.ForBrowser{Mode: protocol.BrowserOff}}
}

func scopedBody(t *testing.T, request *http.Request) []byte {
	data, err := io.ReadAll(request.Body)
	if err != nil {
		t.Error(err)
	}
	return data
}

type mockMigration struct {
	legacy    *fake.Server
	beforeAck func(*scopedTestProduct, protocol.Hello) error
}

func mockScopedServer(t *testing.T, ready <-chan settings.Store, all ...*scopedTestProduct) *httptest.Server {
	t.Helper()
	return mockScopedAndLegacy(t, ready, nil, all...)
}

func mockScopedAndLegacy(t *testing.T, ready <-chan settings.Store, migration *mockMigration, all ...*scopedTestProduct) *httptest.Server {
	t.Helper()
	var lock sync.Mutex
	var store settings.Store
	var getStore sync.Once
	byKey := map[string]*scopedTestProduct{}
	upgraded := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		find := func(code string) *scopedTestProduct {
			if i := slices.IndexFunc(all, func(p *scopedTestProduct) bool { return p.code == code || p.rotation != "" && p.rotation == code }); i >= 0 {
				return all[i]
			}
			return nil
		}
		if migration != nil && r.URL.Path == "/api/outpost/migration" {
			if r.Header.Get("Authorization") != "Bearer "+credential {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			getStore.Do(func() { store = <-ready })
			lock.Lock()
			defer lock.Unlock()
			if r.Method == http.MethodGet {
				offers := protocol.MigrationProducts{Products: []protocol.MigrationProduct{}}
				for _, p := range all {
					if !upgraded[p.product.ID] {
						offers.Products = append(offers.Products, protocol.MigrationProduct{ID: p.product.ID, Name: p.product.Name, Computer: "computer_existing"})
					}
				}
				data, err := protocol.WritePlain(offers)
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Write(data)
				return
			}
			m, err := protocol.ReadPlain[protocol.MigrationClaim](scopedBody(t, r))
			pending, storedErr := store.ProductMigrations()
			i := slices.IndexFunc(all, func(p *scopedTestProduct) bool { return p.product.ID == m.Product })
			if err != nil || storedErr != nil || i < 0 || !slices.ContainsFunc(pending, func(p settings.MigrationCandidate) bool {
				return p.Product.ID == m.Product && p.Computer == "computer_existing" && p.Credential == m.Credential && p.MatchesLegacy(credential)
			}) {
				t.Error("migration did not stage the exact candidate before claiming with the legacy bearer")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			p := all[i]
			p.active = m.Credential
			byKey[m.Credential] = p
			data, _ := protocol.WritePlain(protocol.PairedAs{Product: p.product, Computer: "computer_existing"})
			w.Write(data)
			return
		}
		if migration != nil && r.Header.Get("Authorization") == "Bearer "+credential {
			// Use one HTTP listener for the trial's streams, as CloudReady does.
			migration.legacy.Config.Handler.ServeHTTP(w, r)
			return
		}
		switch r.URL.Path {
		case "/api/outpost/pairing/look":
			request, err := protocol.ReadPlain[protocol.PairingLook](scopedBody(t, r))
			p := find(request.Code)
			if err != nil || p == nil || r.Header.Get("Authorization") != "" {
				t.Error("lookup carried incorrect code or authentication")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			offered := protocol.PairingProduct{Product: p.product}
			if request.Code == p.rotation {
				offered.Rotation = &protocol.PairingRotation{Computer: "computer_" + p.product.ID}
			}
			data, _ := protocol.WritePlain(offered)
			w.Write(data)
			return
		case "/api/outpost/pairing":
			getStore.Do(func() { store = <-ready })
			request, err := protocol.ReadPlain[protocol.Pairing](scopedBody(t, r))
			p := find(request.Code)
			pending, storageErr := store.PendingConnection("http://"+r.Host, request.Code)
			lock.Lock()
			retryRotation := p != nil && request.Code == p.rotation && p.replacement == request
			lock.Unlock()
			staged := pending != nil && pending.Credential == request.Credential
			if err != nil || p == nil || storageErr != nil || !staged && !retryRotation {
				t.Error("claim was sent without a matching saved candidate")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if request.Code == p.rotation {
				lock.Lock()
				if r.Header.Get("Authorization") != "Bearer "+p.claim.Credential || request.Installation != p.claim.Installation ||
					!retryRotation && (pending.PreviousDigest == "" || pending.Computer != "computer_"+p.product.ID) {
					t.Error("rotation did not prove the previous key and staged candidate")
					lock.Unlock()
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if p.replacement.Credential == "" {
					p.replacement, p.active = request, request.Credential
					byKey[request.Credential] = p
					close(p.generation)
					p.generation = make(chan struct{})
					lock.Unlock()
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if p.replacement != request {
					t.Error("lost rotation reply changed the claimant")
				}
				lock.Unlock()
				select {
				case <-r.Context().Done():
					return
				case <-p.recovered:
				}
				data, _ := protocol.WritePlain(protocol.PairedAs{Product: p.product, Computer: "computer_" + p.product.ID})
				w.Write(data)
				return
			}
			if r.Header.Get("Authorization") != "" {
				t.Error("ordinary pairing carried a bearer")
			}
			lock.Lock()
			defer lock.Unlock()
			p.tries++
			if p.tries == 1 {
				p.claim = request
				if p.retry {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
			} else if request != p.claim {
				t.Error("retry changed the claimant")
			}
			byKey[request.Credential], p.active = p, request.Credential
			data, _ := protocol.WritePlain(protocol.PairedAs{Product: p.product, Computer: "computer_" + p.product.ID})
			w.Write(data)
			return
		}
		credential, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		lock.Lock()
		p := byKey[credential]
		var generation <-chan struct{}
		var replacement bool
		if p != nil && credential == p.active {
			generation = p.generation
			replacement = credential == p.replacement.Credential
		}
		lock.Unlock()
		if generation == nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		select {
		case <-p.revoked:
			w.WriteHeader(http.StatusUnauthorized)
			return
		default:
		}
		if p.offline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		body := scopedBody(t, r)
		m, err := protocol.ReadFromComputer(body, protocol.Catalogs)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/api/outpost/connection":
			hello, ok := m.(protocol.Hello)
			if !ok {
				t.Error("expected hello")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if migration != nil {
				lock.Lock()
				first := !upgraded[p.product.ID]
				lock.Unlock()
				if first {
					if err := migration.beforeAck(p, hello); err != nil {
						w.WriteHeader(http.StatusUnprocessableEntity)
						return
					}
					lock.Lock()
					upgraded[p.product.ID] = true
					lock.Unlock()
				}
			}
			p.streams.Add(1)
			p.liveStreams.Add(1)
			defer p.liveStreams.Add(-1)
			p.hellos <- hello
			w.Header().Set("Content-Type", "text/event-stream")
			send := func(data []byte) {
				fmt.Fprintf(w, "data: %s\n\n", data)
				w.(http.Flusher).Flush()
			}
			for _, m := range []protocol.FromServer{
				protocol.Connected{Connection: "conn_" + p.product.ID, Name: p.product.Name, Runner: "outpost_" + p.product.ID},
				protocol.Products{Products: []protocol.ForProduct{{ID: p.product.ID, Name: p.product.Name, Others: protocol.Some, People: 1, Work: protocol.Open, Users: []protocol.Person{p.actor}}}},
			} {
				if hello.Protocol == protocol.ProductOnly {
					m = productOnlyMessage(m)
				}
				data, err := protocol.Write(m, hello.Protocol)
				if err != nil {
					t.Error(err)
					return
				}
				send(data)
			}
			if replacement {
				p.recoveredOnce.Do(func() { close(p.recovered) })
			}
			for {
				select {
				case <-generation:
					return
				case <-r.Context().Done():
					return
				case <-p.drop:
					return
				case <-p.revoked:
					return
				case data := <-p.events:
					send(data)
				}
			}
		case "/api/outpost/connection/conn_" + p.product.ID:
			if _, alive := m.(protocol.Alive); !alive {
				p.messages <- m
			}
			w.WriteHeader(http.StatusNoContent)
			if leave, ok := m.(protocol.Leave); ok && leave.Product == p.product.ID {
				p.revokeOnce.Do(func() { close(p.revoked) })
			}
		default:
			t.Error("message went to the other product's stream")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func pairTestFolder(t *testing.T) string {
	t.Helper()
	var folder string
	if runtime.GOOS == "windows" {
		// The Windows runner's temporary directory is in protected AppData.
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		folder, err = os.MkdirTemp(home, "outpost-test-project-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(folder); err != nil {
				t.Error(err)
			}
		})
	} else {
		folder = t.TempDir()
	}
	real, err := filepath.EvalSymlinks(folder)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func TestScopedPairingUsesSameClaimAndNeedsLocalApproval(t *testing.T) {
	folder := pairTestFolder(t)
	p := mockProduct("shop", "Shop", "AB3CD-EF5GH")
	p.retry = true
	ready := make(chan settings.Store, 1)
	server := mockScopedServer(t, ready, p)
	c, store, runner, desktop := pairingControl(t, settings.Store{}, server.URL, folder, func(s *settings.Settings) {
		s.Account, s.Runner, s.Prompt = "person@example.com", p.actor.ID, "Old account prompt"
		s.Products = append(s.Products, settings.Product{ID: "another_product", Name: "Another product", Others: protocol.No},
			settings.Product{ID: p.product.ID, Name: p.product.Name, Others: protocol.Yes})
	})
	ready <- store
	id := reviewPairing(t, c, "ab3cdef5gh", folder)
	hello := scopedHello(t, p)
	if hello.Protocol != protocol.ProductOnly || hello.Prompt != "" || len(hello.Terminals) != 0 || len(hello.Products) != 1 ||
		hello.Products[0].Product != id || hello.Products[0].Others != protocol.No {
		t.Errorf("scoped hello leaked other inventory or implied local consent: %+v", hello)
	}
	if access := lookProduct(c, id); access == nil || access.Allowed {
		t.Fatal("pairing granted local access")
	}
	sendScoped(t, p, scopedStart(p, "start_denied"))
	scopedMessage(t, p, func(a protocol.Agent) bool {
		return a.Start == "start_denied" && a.State == protocol.Failed && a.Reason == protocol.NotShared
	})
	waitPairing(t, c, "pending local permission", func(s control.State) bool { return lookProduct(c, id).CanAllow })
	c.SetProductAccess(id, true)
	if access := lookProduct(c, id); access == nil || !access.Allowed {
		t.Fatalf("local approval failed: %+v", access)
	}
	wire, err := protocol.Write(scopedStart(p, "start_anonymous"), protocol.ProductScoped)
	if err != nil {
		t.Fatal(err)
	}
	p.events <- []byte(strings.Replace(string(wire), p.actor.ID, "", 1))
	crossProduct := scopedStart(p, "start_elsewhere")
	crossProduct.Product.ID = "another_product"
	sendScoped(t, p, crossProduct)
	fake.Never(t, "an out-of-scope agent started", func() bool { return runner.Count() != 0 })
	if err := c.Change("ask on the desktop before a new chat", func(s *settings.Settings) error {
		s.Permissions.NewChat = protocol.Ask
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	scopedHello(t, p)
	// The old SSE handler shares the fake event channel until cancellation reaches the server.
	fake.Eventually(t, "only the new stream receives starts", func() bool { return p.liveStreams.Load() == 1 })
	sendScoped(t, p, scopedStart(p, "start_eligible"))
	fake.Eventually(t, "Outpost asked on the desktop to start the scoped agent", func() bool {
		asked := desktop.Asked()
		return len(asked) == 1 && strings.HasPrefix(asked[0].ID, "scope:"+p.product.ID+":")
	})
	desktop.Answers <- ask.Yes
	a := runner.Agent(t, 1)
	if a.Job.Folder != folder || a.Job.Product != p.product || a.Job.Sandbox != protocol.SandboxOn {
		t.Fatal("the scoped agent did not use the selected folder and sandbox")
	}
	c.SetProductAccess(id, false)
	fake.Eventually(t, "revoking local approval stopped the agent", func() bool { return a.Ctx.Err() != nil })
}

func TestTwoScopedProductsShareCapacityAndIsolateJobsAndLocalApproval(t *testing.T) {
	folderA, folderB := pairTestFolder(t), pairTestFolder(t)
	a, b := mockProduct("shop", "Shop", "AB3CD-EF5GH"), mockProduct("ledger", "Ledger", "JK6MN-PQ7RS")
	ready := make(chan settings.Store, 1)
	server := mockScopedServer(t, ready, a, b)
	c, store, runner, _ := pairingControl(t, settings.Store{}, server.URL, folderA, func(s *settings.Settings) {
		s.AgentLimit = 2
	}, folderB)
	ready <- store
	for _, job := range []struct {
		*scopedTestProduct
		folder string
	}{{a, folderA}, {b, folderB}} {
		id := reviewPairing(t, c, job.code, job.folder)
		h := scopedHello(t, job.scopedTestProduct)
		if len(h.Products) != 1 || h.Products[0].Product != id || len(h.Agents) != 0 || h.AgentLimit != 2 {
			t.Fatalf("hello has the wrong scope: %+v", h)
		}
		if got := a.streams.Load(); got != 1 {
			t.Fatalf("pairing another product recreated Shop's stream %d times", got)
		}
		waitPairing(t, c, "the local grant can be approved", func(control.State) bool { return lookProduct(c, id).CanAllow })
		c.SetProductAccess(id, true)
		scopedMessage(t, job.scopedTestProduct, func(m protocol.ProductsHere) bool {
			return len(m.Products) == 1 && m.Products[0].Product == id && m.Products[0].Others == protocol.Yes
		})
	}
	bindings, err := store.ProductBindings()
	if err != nil || len(bindings) != 2 || bindings[0].Credential == bindings[1].Credential {
		t.Fatal("the products did not receive separate credentials")
	}

	sendScoped(t, a, scopedStart(a, "start_1"))
	agentA := runner.Agent(t, 1)
	sendScoped(t, b, scopedStart(b, "start_1"))
	agentB := runner.Agent(t, 2)
	if text, err := agentA.Host.(agents.Proposing).Settings(); err == nil || text != "" { // nobody says whose agent it is
		t.Fatalf("an agent of a product connection saw the settings: %s", text)
	}
	if agentA.Job.Product != a.product || agentA.Job.Folder != folderA || agentB.Job.Product != b.product || agentB.Job.Folder != folderB {
		t.Fatal("product starts crossed their folder or job scopes")
	}
	sendScoped(t, a, scopedStart(a, "start_2"))
	scopedMessage(t, a, func(m protocol.Agent) bool {
		return m.Start == "start_2" && m.State == protocol.Failed && m.Reason == protocol.TooMany
	})

	answers := make(chan agents.Answer, 1)
	go func() {
		answer, _ := agentA.Host.Ask(agentA.Ctx, protocol.AskedPushMain, "git push", folderA)
		answers <- answer
	}()
	q := scopedMessage(t, a, func(m protocol.AskPerson) bool { return m.Start == "start_1" && m.To == protocol.ToRunner })
	c.SetProductOperator(a.product.ID, a.actor.ID)
	if access := lookProduct(c, a.product.ID); access.Operator != "" {
		t.Fatal("product-only connection accepted a personal operator")
	}
	sendScoped(t, a, protocol.Answer{Request: q.Request, Allow: true})
	sendScoped(t, b, protocol.Answer{Request: q.Request, Allow: true})
	select {
	case <-answers:
		t.Fatal("a remote answer or another product answered the local operator's request")
	case <-time.After(100 * time.Millisecond):
	}
	if !c.Answer(q.Request, true) {
		t.Fatal("local operator could not approve the request")
	}
	select {
	case answer := <-answers:
		if !answer.Allow {
			t.Fatal("local operator's answer was refused")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("local operator did not answer")
	}
	h := protocol.Hello{}

	b.drop <- struct{}{}
	h = scopedHello(t, b)
	if len(h.Agents) != 1 || h.Agents[0].Start != "start_1" || h.Operator != "" || a.streams.Load() != 1 ||
		agentA.Ctx.Err() != nil || agentB.Ctx.Err() != nil {
		t.Fatal("Ledger's transient disconnect affected other work or failed to rehydrate its own")
	}
	b.revokeOnce.Do(func() { close(b.revoked) })
	fake.Eventually(t, "Ledger's revocation stopped Ledger's work only", func() bool {
		p := lookProduct(c, b.product.ID)
		return p != nil && !p.Active && agentB.Ctx.Err() != nil
	})
	if agentA.Ctx.Err() != nil || lookProduct(c, a.product.ID).Link.State != link.Connected || a.streams.Load() != 1 {
		t.Fatal("Ledger's revoked key affected Shop's link or job")
	}
	agentA.Host.Wake()
	scopedMessage(t, a, func(m protocol.Wake) bool { return m.Start == "start_1" })
	sendScoped(t, a, protocol.Stop{Start: "start_1"})
	fake.Eventually(t, "Shop's job stopped through Shop's stream", func() bool { return agentA.Ctx.Err() != nil })
}

// CloudReady doesn't say whose agent one of a product's own connection is, so its name has to say which one it is.
func TestTheNameOfAnAgentOfAProduct(t *testing.T) {
	folder := pairTestFolder(t)
	a := mockProduct("shop", "Shop", "AB3CD-EF5GH")
	ready := make(chan settings.Store, 1)
	server := mockScopedServer(t, ready, a)
	c, store, runner, person := pairingControl(t, settings.Store{}, server.URL, folder, func(s *settings.Settings) { s.Permissions.NewChat = protocol.Ask })
	ready <- store
	id := reviewPairing(t, c, a.code, folder)
	scopedHello(t, a)
	waitPairing(t, c, "the local grant can be approved", func(control.State) bool { return lookProduct(c, id).CanAllow })
	c.SetProductAccess(id, true)
	scopedMessage(t, a, func(m protocol.ProductsHere) bool {
		return len(m.Products) == 1 && m.Products[0].Others == protocol.Yes
	})

	sendScoped(t, a, scopedStart(a, "start_1"))
	var v view.State
	fake.Eventually(t, "it waits", func() bool { v = view.Of(c.Look()); return len(v.Needs) == 1 })
	if one := v.Needs[0]; one.Name != "Claude Code in Shop" || one.Chat || one.Questions[0].Title != "Start an agent for a new chat?" {
		t.Errorf("%+v", one)
	}
	person.Answers <- ask.Yes
	agent := runner.Agent(t, 1)
	go agent.Host.Ask(agent.Ctx, protocol.AskedPushMain, "git push", folder)
	fake.Eventually(t, "it asks", func() bool { v = view.Of(c.Look()); return len(v.Needs) == 1 && len(v.Needs[0].Questions) == 1 })
	if q := v.Needs[0].Questions[0]; q.Title != "Claude Code in Shop wants to push to main, or merge" {
		t.Error(q.Title)
	}
	fake.Eventually(t, "the question on the desktop", func() bool {
		return slices.ContainsFunc(person.Asked(), func(q ask.Question) bool { return q.Title == "Allow Claude Code in Shop to push to main, or merge?" })
	})

	// A yes from CloudReady doesn't count for it, so nobody is sent there for a command that is too long
	allowed := make(chan agents.Answer, 1)
	go func() {
		said, _ := agent.Host.Ask(agent.Ctx, protocol.AskedDeploy, "echo "+strings.Repeat("a ", 300), folder)
		allowed <- said
	}()
	person.Answers <- ask.No // to the one before
	var long ask.Question
	fake.Eventually(t, "the long one", func() bool {
		all := person.Asked()
		long = all[len(all)-1]
		return long.Title == "Allow Claude Code in Shop to deploy?"
	})
	if long.Yes != "Open Outpost" || !long.Opens || !strings.Contains(long.Text, "See all of it in Outpost, or run: outpost approve") {
		t.Errorf("%+v", long)
	}
	person.Answers <- ask.Yes
	fake.Never(t, "opening it is an answer", func() bool { return len(allowed) > 0 })
	if q := view.Of(c.Look()).Needs[0].Questions[0]; !q.Here || !c.Answer(q.ID, true) {
		t.Errorf("%+v", q)
	}
	if said := <-allowed; !said.Allow {
		t.Error("it wasn't allowed")
	}
}

// CloudReady starts a chat that had no room when it hears of room. It only sees by itself when an agent of the same connection ends.
func TestRoomFromAnotherProductIsSaid(t *testing.T) {
	folderA, folderB := pairTestFolder(t), pairTestFolder(t)
	a, b := mockProduct("shop", "Shop", "AB3CD-EF5GH"), mockProduct("ledger", "Ledger", "JK6MN-PQ7RS")
	ready := make(chan settings.Store, 1)
	server := mockScopedServer(t, ready, a, b)
	c, store, runner, _ := pairingControl(t, settings.Store{}, server.URL, folderA, func(s *settings.Settings) { s.AgentLimit = 1 }, folderB)
	ready <- store
	for _, job := range []struct {
		*scopedTestProduct
		folder string
	}{{a, folderA}, {b, folderB}} {
		id := reviewPairing(t, c, job.code, job.folder)
		scopedHello(t, job.scopedTestProduct)
		waitPairing(t, c, "the local grant can be approved", func(control.State) bool { return lookProduct(c, id).CanAllow })
		c.SetProductAccess(id, true)
		scopedMessage(t, job.scopedTestProduct, func(m protocol.ProductsHere) bool {
			return len(m.Products) == 1 && m.Products[0].Others == protocol.Yes
		})
	}
	sendScoped(t, b, scopedStart(b, "start_1"))
	runner.Agent(t, 1)
	sendScoped(t, a, scopedStart(a, "start_2"))
	scopedMessage(t, a, func(m protocol.Agent) bool { return m.Start == "start_2" && m.Reason == protocol.TooMany })
	sendScoped(t, b, protocol.Stop{Start: "start_1"})
	scopedMessage(t, a, func(m protocol.Kinds) bool { return len(m.Kinds) > 0 })
	sendScoped(t, a, scopedStart(a, "start_3")) // what CloudReady does then
	runner.Agent(t, 2)
}

func storedBinding(t *testing.T, store settings.Store, product string) settings.ProductBinding {
	t.Helper()
	bindings, err := store.ProductBindings()
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(bindings, func(b settings.ProductBinding) bool { return b.Product.ID == product }); i >= 0 {
		return bindings[i]
	}
	t.Fatalf("missing stored binding for %s", product)
	return settings.ProductBinding{}
}

func reviewRotation(t *testing.T, c *control.Control, product, code string) {
	t.Helper()
	c.BeginProductRotation(product, code)
	waitPairing(t, c, "the replacement code was reviewed", func(s control.State) bool {
		return s.Pairing.Target == product && s.Pairing.Rotation && s.Pairing.Product != "" && !s.Pairing.Busy
	})
	c.ConnectPairing(c.Look().Pairing.ID)
}

func TestScopedKeyRotationPreservesRunningJobsAndOfflineDisconnectPersists(t *testing.T) {
	folderA, folderB := pairTestFolder(t), pairTestFolder(t)
	a, b := mockProduct("shop", "Shop", "AB3CD-EF5GH"), mockProduct("ledger", "Ledger", "JK6MN-PQ7RS")
	a.rotation = "RT8VW-XY9ZA"
	ready := make(chan settings.Store, 1)
	server := mockScopedServer(t, ready, a, b)
	c, store, runner, _ := pairingControl(t, settings.Store{}, server.URL, folderA, nil, folderB)
	ready <- store
	for _, job := range []struct {
		*scopedTestProduct
		folder string
	}{{a, folderA}, {b, folderB}} {
		id := reviewPairing(t, c, job.code, job.folder)
		scopedHello(t, job.scopedTestProduct)
		waitPairing(t, c, "the local grant can be approved", func(control.State) bool { return lookProduct(c, id).CanAllow })
		c.SetProductAccess(id, true)
	}
	sendScoped(t, a, scopedStart(a, "start_shop"))
	agentA := runner.Agent(t, 1)
	sendScoped(t, b, scopedStart(b, "start_ledger"))
	agentB := runner.Agent(t, 2)
	before := storedBinding(t, store, a.product.ID)
	reviewRotation(t, c, a.product.ID, a.rotation)
	hello := scopedHello(t, a)
	if len(hello.Agents) != 1 || hello.Agents[0].Start != "start_shop" || hello.Agents[0].State != protocol.Running {
		t.Fatalf("the replacement key did not rehydrate the running start: %+v", hello.Agents)
	}
	waitPairing(t, c, "the replacement key was saved and connected", func(s control.State) bool {
		p := lookProduct(c, a.product.ID)
		rotated := storedBinding(t, store, a.product.ID)
		return !s.Pairing.Busy && p.Link.State == link.Connected && rotated.Credential != before.Credential &&
			rotated.Computer == before.Computer && rotated.Approved
	})
	if runner.Count() != 2 || agentA.Ctx.Err() != nil || agentB.Ctx.Err() != nil || b.streams.Load() != 1 {
		t.Fatal("rotation restarted or stopped live work")
	}
	b.offline.Store(true)
	b.drop <- struct{}{}
	fake.Eventually(t, "Ledger is offline", func() bool { return lookProduct(c, b.product.ID).Link.State == link.Pausing })
	if err := c.DisconnectProduct(b.product.ID); err != nil {
		t.Fatal(err)
	}
	staged := storedBinding(t, store, b.product.ID)
	if !staged.Disconnecting || staged.Credential == "" || staged.Approved || agentB.Ctx.Err() == nil || agentA.Ctx.Err() != nil {
		t.Fatal("offline disconnect did not stop only Ledger and retain its pending leave")
	}
	b.offline.Store(false)
	scopedHello(t, b)
	scopedMessage(t, b, func(m protocol.Leave) bool { return m.Product == b.product.ID })
	fake.Eventually(t, "local disconnect cleared Ledger's key", func() bool {
		p := lookProduct(c, b.product.ID)
		binding := storedBinding(t, store, b.product.ID)
		return p != nil && !p.Active && !p.Disconnecting && binding.Credential == ""
	})
	if agentA.Ctx.Err() != nil || a.streams.Load() != 2 {
		t.Fatal("local disconnect affected the other binding or its agent")
	}
}

// "Try again now" is the only button that the window has while CloudReady can't be reached.
func TestTryAgainNowReconnectsAProduct(t *testing.T) {
	pauses := link.Usual.Pauses
	link.Usual.Pauses = []time.Duration{time.Hour}
	defer func() { link.Usual.Pauses = pauses }()
	folder := pairTestFolder(t)
	a := mockProduct("shop", "Shop", "AB3CD-EF5GH")
	ready := make(chan settings.Store, 1)
	server := mockScopedServer(t, ready, a)
	c, store, _, _ := pairingControl(t, settings.Store{}, server.URL, folder, nil)
	ready <- store
	id := reviewPairing(t, c, a.code, folder)
	scopedHello(t, a)
	a.offline.Store(true)
	a.drop <- struct{}{}
	fake.Eventually(t, "offline", func() bool { return lookProduct(c, id).Link.State == link.Pausing })
	a.offline.Store(false)
	if v := view.Of(c.Look()); v.Trouble == nil || v.Trouble.Do != view.TryAgain {
		t.Fatalf("no button: %+v", v.Trouble)
	}
	hands := view.Hands{Control: c, Browse: func(string) error { return nil }, Quit: func() {}, Where: "in the test"}
	if err := hands.Do(view.Action{Do: view.TryAgain}); err != nil {
		t.Fatal(err)
	}
	fake.Eventually(t, "it connects at once", func() bool { return lookProduct(c, id).Link.State == link.Connected })
}

func migrateTestProduct(t *testing.T, c *control.Control, p *scopedTestProduct) {
	t.Helper()
	fake.Eventually(t, "an authorized migration offer", func() bool {
		return slices.ContainsFunc(c.Look().Upgrades, func(one control.ProductUpgrade) bool { return one.ID == p.product.ID && one.Ready })
	})
	c.BeginProductUpgrade(p.product.ID)
	waitPairing(t, c, "the existing product and folder were reviewed", func(s control.State) bool {
		return s.Pairing.Upgrade && s.Pairing.Product == p.product.Name
	})
	c.ConnectPairing(c.Look().Pairing.ID)
}

func startOnLegacy(t *testing.T, server *fake.Server, runner *fake.Runner, start protocol.Start, n int) *fake.Agent {
	t.Helper()
	// The real CloudReady offers the same pending start on each connection until it gets an answer.
	last := 0
	fake.Eventually(t, "the legacy start was delivered: "+start.Start, func() bool {
		if runner.Count() >= n {
			return true
		}
		last = server.SendOnNewConnection(start, last)
		return false
	})
	return runner.Agent(t, n)
}

func TestMigrationReadinessMixedDispatchAndLegacyRetirement(t *testing.T) {
	folderA, folderB := pairTestFolder(t), pairTestFolder(t)
	a, b := mockProduct("shop", "Shop", "AB3CD-EF5GH"), mockProduct("ledger", "Ledger", "JK6MN-PQ7RS")
	legacy := fake.NewServer(t)
	legacy.Know(credential)
	legacy.Speaks(protocol.Naming)
	catalog := func(products ...*scopedTestProduct) []protocol.ForProduct {
		all := []protocol.ForProduct{}
		for _, p := range products {
			all = append(all, protocol.ForProduct{ID: p.product.ID, Name: p.product.Name, Others: protocol.Some,
				People: 1, Work: protocol.Open, Users: []protocol.Person{p.actor}})
		}
		return all
	}
	legacy.Has(catalog(a, b)...)
	var refusal atomic.Bool
	refusal.Store(true)
	var c *control.Control
	ready := make(chan settings.Store, 1)
	server := mockScopedAndLegacy(t, ready, &mockMigration{legacy: legacy, beforeAck: func(p *scopedTestProduct, h protocol.Hello) error {
		if len(h.Products) != 1 || h.Products[0].Product != p.product.ID || h.Products[0].Others != protocol.Yes ||
			!h.Products[0].Alone || h.Sandbox != protocol.SandboxOn || h.Operator != "" {
			t.Errorf("migration hello didn't identify exactly the authorized product and folder: %+v", h)
		}
		if p == a && refusal.Swap(false) {
			return errors.New("the terminal handoff still needs to finish")
		}
		if p == a {
			legacy.Has(catalog(b)...)
			return nil
		}
		legacy.Know("")
		legacy.Drop()
		fake.Eventually(t, "the old stream was retired before acknowledgement", func() bool { return !c.Look().Legacy })
		return nil
	}}, a, b)
	saved := settings.Store{Folder: filepath.Join(t.TempDir(), "outpost")}
	if err := saved.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	var runner *fake.Runner
	c, saved, runner, _ = pairingControl(t, saved, server.URL, folderA, func(s *settings.Settings) {
		s.Account, s.Runner = "runner@example.com", fake.Runs.ID
		s.Products = []settings.Product{
			{ID: a.product.ID, Name: a.product.Name, Folder: folderA, Others: protocol.Yes},
			{ID: b.product.ID, Name: b.product.Name, Folder: folderB, Others: protocol.Yes},
		}
	})
	ready <- saved
	legacy.Connected(1)
	fake.Eventually(t, "Outpost is ready on the legacy connection", func() bool {
		state := c.Look()
		return state.Link.State == link.Connected && len(state.Upgrades) == 2
	})
	own := scopedStart(a, "start_own")
	own.By, own.Own = fake.Runs, true
	personal := startOnLegacy(t, legacy, runner, own, 1)
	fake.Eventually(t, "the personal job blocks migration", func() bool {
		return slices.ContainsFunc(c.Look().Upgrades, func(one control.ProductUpgrade) bool {
			return one.ID == a.product.ID && !one.Ready && strings.Contains(one.Why, "personal agent")
		})
	})
	legacy.Send(protocol.Stop{Start: own.Start})
	fake.Eventually(t, "the personal agent ended", func() bool { return personal.Ctx.Err() != nil })
	agentA := startOnLegacy(t, legacy, runner, scopedStart(a, "start_shared"), 2)
	migrateTestProduct(t, c, a)
	fake.Eventually(t, "readiness refusal kept the account connection", func() bool {
		return c.Look().Legacy && slices.ContainsFunc(c.Look().Upgrades, func(one control.ProductUpgrade) bool {
			return one.ID == a.product.ID && one.Ready && strings.Contains(one.Why, "terminal handoff")
		})
	})
	if agentA.Ctx.Err() != nil {
		t.Fatal("a readiness failure stopped the legacy agent")
	}
	migrateTestProduct(t, c, a)
	helloA := scopedHello(t, a)
	if len(helloA.Agents) != 1 || helloA.Agents[0].Start != "start_shared" {
		t.Fatalf("migration did not preserve the eligible existing job: %+v", helloA.Agents)
	}
	fake.Eventually(t, "Shop's live agent moved to the scoped dispatcher", func() bool {
		p := lookProduct(c, a.product.ID)
		return p != nil && p.Active && p.Link.State == link.Connected
	})
	agentA.Host.Wake()
	scopedMessage(t, a, func(m protocol.Wake) bool { return m.Start == "start_shared" })
	legacy.Drop()
	agentB := startOnLegacy(t, legacy, runner, scopedStart(b, "start_legacy_sibling"), 3)
	if agentB.Job.Folder != folderB || agentA.Ctx.Err() != nil {
		t.Fatal("Shop's migration stopped its work or interfered with legacy dispatch for Ledger")
	}
	migrateTestProduct(t, c, b)
	helloB := scopedHello(t, b)
	if len(helloB.Agents) != 1 || helloB.Agents[0].Start != "start_legacy_sibling" {
		t.Fatalf("the final migration did not preserve the eligible existing job: %+v", helloB.Agents)
	}
	fake.Eventually(t, "the last legacy credential was removed with both jobs still running", func() bool {
		key, err := saved.Credential()
		return err == nil && key == "" && agentA.Ctx.Err() == nil && agentB.Ctx.Err() == nil
	})
	if len(c.Look().Connections) != 2 || runner.Count() != 3 {
		t.Fatal("migration changed the number of agents or scoped connections")
	}
	agentB.Host.Wake()
	scopedMessage(t, b, func(m protocol.Wake) bool { return m.Start == "start_legacy_sibling" })
}

func TestDisconnectDuringProductKeySwitch(t *testing.T) {
	t.Run("new key accepted", func(t *testing.T) { disconnectDuringProductKeySwitch(t, false) })
	t.Run("new key refused", func(t *testing.T) { disconnectDuringProductKeySwitch(t, true) })
}

func disconnectDuringProductKeySwitch(t *testing.T, refuse bool) {
	t.Helper()
	folderA, folderB := pairTestFolder(t), pairTestFolder(t)
	a, b := mockProduct("shop", "Shop", "AB3CD-EF5GH"), mockProduct("ledger", "Ledger", "JK6MN-PQ7RS")
	legacy := fake.NewServer(t)
	legacy.Know(credential)
	legacy.Speaks(protocol.Naming)
	shop := protocol.ForProduct{ID: a.product.ID, Name: a.product.Name, Others: protocol.Some, People: 1}
	ledger := protocol.ForProduct{ID: b.product.ID, Name: b.product.Name, Others: protocol.Some, People: 1}
	legacy.Has(shop, ledger)
	ready := make(chan settings.Store, 1)
	switching, finish := make(chan struct{}), make(chan struct{})
	var done sync.Once
	release := func() { done.Do(func() { close(finish) }) }
	server := mockScopedAndLegacy(t, ready, &mockMigration{legacy: legacy, beforeAck: func(p *scopedTestProduct, h protocol.Hello) error {
		if p != a {
			return errors.New("only Shop switches keys")
		}
		// The old catalog has lost Shop, but the new stream has not confirmed the key to Outpost.
		legacy.Has(ledger)
		close(switching)
		<-finish
		if refuse {
			return errors.New("the legacy attachment was removed before cutover")
		}
		return nil
	}}, a, b)
	defer release()
	saved := settings.Store{Folder: filepath.Join(t.TempDir(), "outpost")}
	if err := saved.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	c, saved, runner, _ := pairingControl(t, saved, server.URL, folderA, func(s *settings.Settings) {
		s.Account, s.Runner = "runner@example.com", fake.Runs.ID
		s.Products = []settings.Product{
			{ID: a.product.ID, Name: a.product.Name, Folder: folderA, Others: protocol.Yes},
			{ID: b.product.ID, Name: b.product.Name, Folder: folderB, Others: protocol.Yes},
		}
	})
	ready <- saved
	legacy.Connected(1)
	aJob := startOnLegacy(t, legacy, runner, scopedStart(a, "start_shop"), 1)
	bJob := startOnLegacy(t, legacy, runner, scopedStart(b, "start_ledger"), 2)
	migrateTestProduct(t, c, a)
	select {
	case <-switching:
	case <-time.After(15 * time.Second):
		t.Fatal("the product key switch never reached CloudReady")
	}
	if err := c.DisconnectProduct(a.product.ID); err != nil {
		t.Fatal(err)
	}
	settingsNow, err := saved.Load()
	if err != nil || !slices.Contains(settingsNow.Leaving, a.product.ID) || settingsNow.Product(a.product.ID) == nil ||
		aJob.Ctx.Err() == nil || bJob.Ctx.Err() != nil {
		t.Fatalf("disconnect did not stop and fence Shop during cutover: %v, %v", settingsNow.Leaving, err)
	}
	late := scopedStart(a, "start_late_legacy")
	last := 0
	fake.Eventually(t, "the old stream cannot start a job after disconnect", func() bool {
		if strings.Contains(legacy.States(late.Start), "failed:not-shared") {
			return true
		}
		last = legacy.SendOnNewConnection(late, last)
		return false
	})
	release()
	if refuse {
		fake.Eventually(t, "the refused switch settled the acknowledged legacy leave", func() bool {
			now, err := saved.Load()
			return err == nil && now.Product(a.product.ID) == nil && !slices.Contains(now.Leaving, a.product.ID)
		})
	} else {
		scopedHello(t, a)
		scopedMessage(t, a, func(m protocol.Leave) bool { return m.Product == a.product.ID })
		fake.Eventually(t, "the new product key was revoked", func() bool {
			binding := storedBinding(t, saved, a.product.ID)
			return binding.Credential == "" && !binding.Approved
		})
	}
	settingsNow, err = saved.Load()
	if err != nil || slices.Contains(settingsNow.Leaving, a.product.ID) || runner.Count() != 2 || bJob.Ctx.Err() != nil {
		t.Fatal("the pending disconnect did not settle independently")
	}
}

func TestMigrationRestoresCandidateAfterCloudReadyRetiredLegacyKey(t *testing.T) {
	checkMigrationRestart(t, protocol.Yes, protocol.Yes)
}

func TestMigrationKeepsLegacyLocalDenialAfterRestart(t *testing.T) {
	t.Run("previously denied", func(t *testing.T) {
		checkMigrationRestart(t, protocol.No, protocol.No)
	})
	t.Run("denied after the candidate was staged", func(t *testing.T) {
		checkMigrationRestart(t, protocol.Yes, protocol.No)
	})
}

func checkMigrationRestart(t *testing.T, before, after protocol.Agreed) {
	t.Helper()
	folder := pairTestFolder(t)
	p := mockProduct("shop", "Shop", "AB3CD-EF5GH")
	legacy := fake.NewServer(t)
	legacy.Know(credential)
	legacy.Speaks(protocol.Naming)
	ready := make(chan settings.Store, 1)
	server := mockScopedAndLegacy(t, ready, &mockMigration{legacy: legacy, beforeAck: func(_ *scopedTestProduct, h protocol.Hello) error {
		if len(h.Products) != 1 || h.Products[0].Product != p.product.ID ||
			h.Products[0].Folder != settings.Show(folder) || h.Products[0].Others != before ||
			!h.Products[0].Alone || h.Sandbox != protocol.SandboxOn {
			return errors.New("the candidate was not ready")
		}
		legacy.Know("")
		return nil
	}}, p)
	store := settings.Store{Folder: filepath.Join(t.TempDir(), "outpost")}
	configure := func(s *settings.Settings) {
		s.Account, s.Runner = "runner@example.com", fake.Runs.ID
		s.Products = []settings.Product{{ID: p.product.ID, Name: p.product.Name, Folder: folder, Others: before, Refused: before == protocol.No}}
	}
	now, err := store.Change(func(s *settings.Settings) error {
		configure(s)
		s.Server = server.URL
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	ready <- store
	candidate, installation, err := store.StageProductMigration(server.URL, credential, folder, protocol.MigrationProduct{
		ID: p.product.ID, Name: p.product.Name, Computer: "computer_existing",
	})
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Approved != (before == protocol.Yes) {
		t.Fatal("the protected candidate did not keep the legacy local sharing decision")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := link.NewClient(server.URL, credential, "0.9.4")
	if _, err := client.StageMigration(ctx, protocol.MigrationClaim{Product: p.product.ID, Credential: candidate.Credential, Installation: installation}); err != nil {
		t.Fatal(err)
	}

	// The first process sends the ready hello and loses its response before saving a promoted key.
	body, err := protocol.Write(protocol.Hello{
		Protocol: protocol.ProductScoped, Version: "0.9.4", Name: "Outpost pairing trial", System: protocol.Linux,
		Products:    []protocol.ToldProduct{{Product: p.product.ID, Folder: settings.Show(folder), Alone: true, Others: before}},
		Permissions: now.Permissions, Sandbox: protocol.SandboxOn, AgentLimit: now.AgentLimit,
		OthersMay: protocol.OthersMay{PushMain: now.OthersPushMain, Deploy: now.OthersDeploy}, AgentBrowser: "off",
	}, protocol.ProductScoped)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/outpost/connection", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+candidate.Credential)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	cancel()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("CloudReady did not take over the binding: %s", res.Status)
	}
	scopedHello(t, p)
	fake.Eventually(t, "the first process's scoped stream closed", func() bool { return p.liveStreams.Load() == 0 })
	if active, err := store.ProductConnection(); err != nil || active != nil {
		t.Fatal("the simulated first process promoted the key locally")
	}
	if key, err := store.Credential(); err != nil || key != credential {
		t.Fatal("the simulated first process did not leave behind its old key")
	}

	if after != before {
		if _, err := store.Change(func(s *settings.Settings) error {
			product := s.Product(p.product.ID)
			product.Others, product.Refused = after, after == protocol.No
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// A fresh controller reads the existing protected store and does not need another review or claim.
	c, store, runner, _ := pairingControl(t, store, server.URL, folder, nil)
	resumed := scopedHello(t, p)
	if len(resumed.Products) != 1 || resumed.Products[0].Others != after {
		t.Fatalf("the restarted candidate did not announce the latest local sharing decision: %+v", resumed.Products)
	}
	if after != protocol.Yes && len(resumed.Agents) != 0 {
		t.Fatal("the unapproved product announced legacy work")
	}
	approved := after == protocol.Yes
	fake.Eventually(t, "the confirmed candidate was saved and the final legacy key was removed", func() bool {
		access := lookProduct(c, p.product.ID)
		active, activeErr := store.ProductConnection()
		pending, pendingErr := store.ProductMigrations()
		old, oldErr := store.Credential()
		return access != nil && access.Active && access.Allowed == approved && access.Link.State == link.Connected &&
			activeErr == nil && active != nil && *active == candidate.ProductConnection &&
			pendingErr == nil && len(pending) == 0 && oldErr == nil && old == "" &&
			storedBinding(t, store, p.product.ID).Approved == approved
	})
	if !approved {
		fake.Eventually(t, "the cloud grant awaits approval in product permissions", func() bool {
			p := lookProduct(c, p.product.ID)
			return p != nil && !p.Allowed && p.CanAllow && len(p.Users) == 0
		})
		sendScoped(t, p, scopedStart(p, "start_still_denied"))
		scopedMessage(t, p, func(a protocol.Agent) bool {
			return a.Start == "start_still_denied" && a.State == protocol.Failed && a.Reason == protocol.NotShared
		})
		if runner.Count() != 0 {
			t.Fatal("a cloud grant bypassed the computer's legacy denial")
		}
	}
}

func TestAProductThatIsPausedInCloudReady(t *testing.T) {
	folder := pairTestFolder(t)
	a := mockProduct("shop", "Shop", "AB3CD-EF5GH")
	ready := make(chan settings.Store, 1)
	server := mockScopedServer(t, ready, a)
	c, store, _, _ := pairingControl(t, settings.Store{}, server.URL, folder, nil)
	ready <- store
	reviewPairing(t, c, a.code, folder)
	scopedHello(t, a)
	for work, line := range map[protocol.Work]string{protocol.Paused: "Paused in CloudReady", protocol.Halted: "Stopped in CloudReady", protocol.Open: ""} {
		sendScoped(t, a, protocol.Products{Products: []protocol.ForProduct{{ID: a.product.ID, Name: a.product.Name, Others: protocol.Some, People: 1, Work: work}}})
		fake.Eventually(t, string(work), func() bool { return view.Of(c.Look()).Held == line })
	}
}
