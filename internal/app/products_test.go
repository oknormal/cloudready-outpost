package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// coded is a CloudReady that gives products by pairing codes. Behind it, each has a server of its own, because that only knows one key.
type coded struct {
	*httptest.Server
	t       *testing.T
	mu      sync.Mutex
	codes   map[string]protocol.Product
	rotates map[string]bool // the codes that are for another key
	behind  map[string]*fake.Server
	account *fake.Server // for all other keys
}

func (r *trial) coded() *coded {
	s := &coded{t: r.t, codes: map[string]protocol.Product{}, rotates: map[string]bool{}, behind: map[string]*fake.Server{}, account: r.server}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	r.t.Cleanup(func() {
		r.end(context.Background())
		s.CloseClientConnections()
		s.Close()
	})
	if _, err := r.Store.Change(func(now *settings.Settings) error { now.Server = s.URL; return nil }); err != nil {
		r.t.Fatal(err)
	}
	return s
}

// gives has a product that everyone in it can use on the computer, and its code.
func (s *coded) gives(code, id, name string) *fake.Server {
	one := fake.NewServer(s.t)
	one.RunBy("product_connection")
	one.Has(protocol.ForProduct{ID: id, Name: name, Others: protocol.Everyone})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.codes[code], s.behind[id] = protocol.Product{ID: id, Name: name}, one
	return one
}

func (s *coded) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	s.mu.Lock()
	defer s.mu.Unlock()
	answer := func(m any) { data, _ := json.Marshal(m); w.Write(data) }
	var asked struct{ Code, Credential, Product string }
	json.Unmarshal(body, &asked)
	product, known := s.codes[asked.Code]
	switch r.URL.Path {
	case "/api/outpost/pairing/look", "/api/outpost/pairing":
		switch {
		case !known:
			w.WriteHeader(http.StatusNotFound)
		case strings.HasSuffix(r.URL.Path, "/look"):
			offer := protocol.PairingProduct{Product: product}
			if s.rotates[asked.Code] {
				offer.Rotation = &protocol.PairingRotation{Computer: "computer_" + product.ID}
			}
			answer(offer)
		default:
			s.behind[product.ID].Know(asked.Credential)
			answer(protocol.PairedAs{Product: product, Computer: "computer_" + product.ID})
		}
		return
	case "/api/outpost/migration":
		if r.Method == http.MethodGet {
			offers := protocol.MigrationProducts{Products: []protocol.MigrationProduct{}}
			for id, one := range s.behind {
				if one.Known() == "" {
					offers.Products = append(offers.Products, protocol.MigrationProduct{ID: id, Name: s.codes[id].Name, Computer: "computer_" + id})
				}
			}
			answer(offers)
			return
		}
		s.behind[asked.Product].Know(asked.Credential)
		answer(protocol.PairedAs{Product: s.codes[asked.Product], Computer: "computer_" + asked.Product})
		return
	}
	to := s.account
	for _, one := range s.behind {
		if key := one.Known(); key != "" && r.Header.Get("Authorization") == "Bearer "+key {
			to = one
		}
	}
	s.mu.Unlock()
	defer s.mu.Lock()
	to.Config.Handler.ServeHTTP(w, r)
}

// at writes a folder as the system does.
func at(text string) string { return strings.ReplaceAll(text, "~/", "~"+string(filepath.Separator)) }

func (r *trial) lastAsked() ask.Question {
	all := r.person.Asked()
	return all[len(all)-1]
}

// A computer without a screen has only the commands, from the first one on.
func TestConnectAProductWithItsCode(t *testing.T) {
	r := set(t)
	cloud := r.coded()
	shop := cloud.gives("AB3CD-EF5GH", "prod_shop", "Shop")
	has(t, r.must("products"), "No product is connected", "outpost products --connect CODE")
	has(t, r.must("status"), "outpost products --connect CODE")

	if said, err := r.do("products", "--connect", "ZZZZZ-ZZZZZ", "--folder", r.Folder); err == nil || !strings.Contains(err.Error(), "invalid or has expired") {
		t.Fatalf("%v\n%s", err, said)
	}
	if said, err := r.do("products", "--connect", "AB3CD-EF5GH", "--folder", "~"); err == nil || !strings.Contains(err.Error(), "logins and settings") {
		t.Fatalf("%v\n%s", err, said)
	}
	// Without a terminal nobody can be asked for the folder, so it has to be in the command
	if _, err := r.do("products", "--connect", "AB3CD-EF5GH"); err == nil || !strings.Contains(err.Error(), "--folder") {
		t.Fatal(err)
	}
	r.person.Answers <- ask.No
	if _, err := r.do("products", "--connect", "AB3CD-EF5GH", "--folder", r.Folder); err == nil || r.keys() != "" || shop.Known() != "" {
		t.Fatalf("connected after a no: %v", err)
	}
	if q := r.lastAsked(); q.Title != "Connect to Shop?" || !strings.Contains(q.Text, at("Its agents work in ~/shop")) {
		t.Errorf("%+v", q)
	}
	if s, _, _ := r.connections(); s.Pairing.Product != "" {
		t.Errorf("the window still asks: %+v", s.Pairing)
	}

	r.person.Answers <- ask.Yes
	if noSandbox() { // then nobody can be allowed
		has(t, r.must("products", "--connect", "ab3cdef5gh", "--folder", r.Folder), "Shop is connected. No agent of it starts yet: there is no sandbox on this system")
		return
	}
	has(t, r.must("products", "--connect", "ab3cdef5gh", "--folder", r.Folder), "Shop is connected. No agent of it starts until you allow it: outpost products --allow Shop")
	shop.Connected(1)
	const waits = "Waiting for you: outpost products --allow Shop"
	has(t, r.must("products"), at("Shop  Connected. ~/shop. ")+waits)
	has(t, r.must("status"), "Shop: Connected. "+waits)

	r.person.Answers <- ask.No
	if _, err := r.do("products", "--allow", "shop"); err == nil {
		t.Error("allowed after a no")
	}
	if q := r.lastAsked(); q.Title != "Allow product use for Shop?" || !strings.Contains(q.Text, "Everyone in the product who can use this Outpost can run agents here then") || !strings.Contains(q.Text, at("~/shop")) {
		t.Errorf("%+v", q)
	}
	has(t, r.must("products"), waits)
	r.person.Answers <- ask.Yes
	has(t, r.must("products", "--allow", "shop"), "Shop is allowed", "--revoke Shop")
	has(t, r.must("products"), at("Connected. ~/shop. Allowed on this computer"))
	if said := r.must("status"); strings.Contains(said, waits) {
		t.Error(said)
	}

	r.must("agents", "on", "claude-code")
	shop.Send(protocol.Start{Start: "start_1", Chat: "chat_1", Product: protocol.Product{ID: "prod_shop", Name: "Shop"}, By: protocol.Person{ID: "start_1", Name: "Product"},
		Key: fake.Key, Lasts: 600_000, Agent: protocol.ClaudeCode})
	agent := r.Runner.(*fake.Runner).Agent(t, 1)
	asked := len(r.person.Asked())
	has(t, r.must("products", "--revoke", "Shop"), "isn't allowed on this computer any more")
	fake.Eventually(t, "its agent stops", func() bool { return agent.Ctx.Err() != nil })
	if len(r.person.Asked()) != asked {
		t.Error("it asked before it took something away")
	}
}

func TestConnectAsksForTheFolder(t *testing.T) {
	r := set(t)
	r.coded().gives("AB3CD-EF5GH", "prod_shop", "Shop")
	r.Terminal = typing("later\n")
	if _, err := r.do("products", "--connect", "AB3CD-EF5GH"); err == nil || r.keys() != "" {
		t.Fatal(err)
	}
	fresh := filepath.Join(filepath.Dir(r.Folder), "products", "shop")
	r.Terminal = typing("1\n")
	r.person.Answers <- ask.No
	if _, err := r.do("products", "--connect", "AB3CD-EF5GH"); err == nil {
		t.Fatal("connected after a no")
	}
	if _, err := os.Stat(fresh); err == nil {
		t.Error("the folder of a connection that isn't there stays")
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("products", "--connect", "AB3CD-EF5GH"), "Shop is connected")
	if got := r.works(); got != at("~/products/shop") {
		t.Error(got)
	}
}

func TestATypedFolderThatIsNotThere(t *testing.T) {
	r := set(t)
	if _, err := r.where().At(t.Context(), settings.Settings{}, "prod_shop", "Shop", filepath.Join(filepath.Dir(r.Folder), "blog"), true); err == nil || err.Error() != at("~/blog isn't there") {
		t.Error(err)
	}
}

func TestConnectMakesTheFolderOnceItIsAgreedTo(t *testing.T) {
	r := set(t)
	r.coded().gives("AB3CD-EF5GH", "prod_shop", "Shop")
	fresh := filepath.Join(filepath.Dir(r.Folder), "products")
	r.person.Answers <- ask.No
	if _, err := r.do("products", "--connect", "AB3CD-EF5GH", "--folder", "~/products/web"); err == nil {
		t.Fatal("connected after a no")
	}
	if q := r.lastAsked(); !strings.Contains(q.Text, at("Its agents work in the new folder ~/products/web.")) {
		t.Errorf("%+v", q)
	}
	if _, err := os.Stat(fresh); err == nil {
		t.Error("the folder was made before anybody agreed")
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("products", "--connect", "AB3CD-EF5GH", "--folder", "~/products/web"), "Shop is connected")
	if got := r.works(); got != at("~/products/web") {
		t.Error(got)
	}
	if is, err := os.Stat(filepath.Join(fresh, "web")); err != nil || !is.IsDir() {
		t.Error(err)
	}
}

func TestReplaceTheKeyOfAProduct(t *testing.T) {
	r := set(t)
	cloud := r.coded()
	shop := cloud.gives("AB3CD-EF5GH", "prod_shop", "Shop")
	r.person.Answers <- ask.Yes
	r.must("products", "--connect", "AB3CD-EF5GH", "--folder", r.Folder)
	before := shop.Known()
	cloud.mu.Lock()
	cloud.codes["ST6VW-X7YZ2"], cloud.rotates["ST6VW-X7YZ2"] = cloud.codes["AB3CD-EF5GH"], true
	cloud.mu.Unlock()
	if _, err := r.do("products", "--connect", "ST6VW-X7YZ2", "--folder", r.Folder); err == nil || !strings.Contains(err.Error(), "replacement code") {
		t.Error(err)
	}
	r.person.Answers <- ask.No
	if _, err := r.do("products", "--new-key", "ST6VW-X7YZ2"); err == nil || shop.Known() != before {
		t.Errorf("replaced after a no: %v", err)
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("products", "--new-key", "ST6VW-X7YZ2", "--product", "Shop"), "The key for Shop is replaced")
	if now := r.binding("prod_shop"); now.Credential == before || now.Credential != shop.Known() {
		t.Error("it still has the key of before")
	}
}

func TestDisconnectAProduct(t *testing.T) {
	r := set(t)
	shop, bakery := r.pair("prod_shop", "Shop"), r.pair("prod_bakery", "Corner Bakery")
	if _, err := r.do("products", "--disconnect", "Shop"); err == nil || !strings.Contains(err.Error(), "outpost start") {
		t.Errorf("nothing runs: %v", err)
	}
	r.must("start")
	shop.Connected(1)
	bakery.Connected(1)
	r.person.Answers <- ask.No
	if _, err := r.do("products", "--disconnect", "corner bakery"); err == nil || r.keys() != "Corner Bakery and Shop" {
		t.Errorf("disconnected after a no: %v", err)
	}
	if q := r.lastAsked(); q.Title != "Disconnect Corner Bakery?" || q.Text != at("Its agents will stop. Your files stay in this folder: ~/prod_bakery.") {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("products", "--disconnect", "corner bakery"), "Corner Bakery is disconnected")
	if !left(bakery, "prod_bakery") || left(shop, "prod_shop") || r.keys() != "Shop" {
		t.Error("it isn't only the bakery")
	}
	if noSandbox() {
		return
	}
	// Nobody can use it in CloudReady, so there is nothing to allow yet
	has(t, r.must("products"), "Not allowed on this computer yet: nobody can use it yet")
	if _, err := r.do("products", "--allow", "Shop"); err == nil || !strings.Contains(err.Error(), "Choose who in CloudReady") {
		t.Error(err)
	}
}

func TestGiveAProductOfTheAccountAKeyOfItsOwn(t *testing.T) {
	if noSandbox() {
		t.Skip("a key of its own needs the sandbox")
	}
	r := installed(t)
	cloud := r.coded()
	r.must("stop")
	shop := cloud.gives(fake.Product.ID, fake.Product.ID, fake.Product.Name) // by its id in place of a code
	if _, err := r.Store.Change(func(s *settings.Settings) error {
		s.CommonFolder = ""
		s.Give(fake.Product.ID, fake.Product.Name, r.Folder)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	has(t, r.must("products"), "Outpost isn't running", at("Shop  Over your account. ~/shop"))
	r.must("start")
	r.server.Connected(2)
	has(t, r.must("products"), at("Shop  Connected over your account. ~/shop"))
	if _, err := r.do("products", "--allow", "Shop"); err == nil || !strings.Contains(err.Error(), "outpost connect") {
		t.Error(err)
	}
	r.person.Answers <- ask.No
	if _, err := r.do("products", "--upgrade", "Shop"); err == nil || shop.Known() != "" {
		t.Errorf("it has a key after a no: %v", err)
	}
	if q := r.lastAsked(); q.Title != "Use a product key for Shop?" || !strings.Contains(q.Text, at("~/shop")) {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("products", "--upgrade", "Shop"), "Shop has a key of its own now")
	if r.binding(fake.Product.ID).Credential != shop.Known() {
		t.Error("it is another key")
	}
}

func TestProductsAreNamed(t *testing.T) {
	all := linkedIn(control.State{Connections: []control.ProductAccess{
		{ID: "prod_a", Name: "Shop", Folder: "~/a"}, {ID: "prod_b", Name: "shop", Folder: "~/b"}, {ID: "prod_c", Name: "Corner Bakery"}, {ID: "prod_d", Name: `"; rm -rf ~ #`},
	}})
	for name, id := range map[string]string{"prod_b": "prod_b", "corner bakery": "prod_c", `"; rm -rf ~ #`: "prod_d"} {
		if p, err := find(all, name); err != nil || p.id != id {
			t.Errorf("%s: %+v, %v", name, p, err)
		}
	}
	for name, says := range map[string]string{"Shop": "prod_a in ~/a, prod_b in ~/b", "Blog": "Corner Bakery", "": "--product"} {
		if p, err := find(all, name); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %+v, %v", name, p, err)
		}
	}
	for _, p := range all {
		want := p.id
		if p.id == "prod_c" {
			want = `"Corner Bakery"`
		}
		if got := typed(p, all); got != want {
			t.Errorf("%s is typed as %s", p.id, got)
		}
	}
}

func TestProductsSayWhatIsInTheWay(t *testing.T) {
	good := control.ProductAccess{ID: "prod_shop", Name: "Shop", Active: true, Link: link.Status{State: link.Connected}, Sandbox: "Sandbox on", Folder: "~/shop", Grant: "Named product members"}
	for says, change := range map[string]func(*control.ProductAccess){
		"Not connected any more. ~/shop. Connect it again with: outpost products --connect CODE": func(p *control.ProductAccess) { p.Active, p.Link.State = false, link.LoggedOut },
		"Disconnecting; waiting for CloudReady. ~/shop":                                          func(p *control.ProductAccess) { p.Disconnecting = true },
		"Connected: Review the rules. ~/shop":                                                    func(p *control.ProductAccess) { p.Wrong = "Review the rules." },
		"the sandbox is off. Turn it on with: outpost permissions --sandbox on":                  func(p *control.ProductAccess) { p.Sandbox = "Sandbox off" },
		"Not connected, trying again: offline. ~/shop. Allowed on this computer": func(p *control.ProductAccess) {
			p.Allowed, p.Link = true, link.Status{State: link.Pausing, Why: "offline"}
		},
	} {
		if noSandbox() && strings.Contains(says, "the sandbox is off") {
			continue
		}
		p := good
		change(&p)
		s := control.State{Connections: []control.ProductAccess{p}}
		all := linkedIn(s)
		if got := all[0].about(s, all); !strings.HasSuffix(got, says) {
			t.Errorf("%q isn't the end of %q", says, got)
		}
	}
}

// After an update, the one that runs can be older than the command, and says nothing to what it doesn't know.
func TestAnOlderOutpostRuns(t *testing.T) {
	r := set(t)
	if _, err := r.Store.Change(func(*settings.Settings) error { return nil }); err != nil {
		t.Fatal(err)
	}
	socket, err := net.Listen("unix", r.Store.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	go func() {
		for {
			line, err := socket.Accept()
			if err != nil {
				return
			}
			var asked struct{ Do string }
			if json.NewDecoder(line).Decode(&asked); asked.Do == "look" {
				json.NewEncoder(line).Encode(map[string]any{})
			}
			line.Close()
		}
	}()
	if _, err := r.do("products", "--connect", "AB3CD-EF5GH"); err == nil || !strings.Contains(err.Error(), "older than this command") {
		t.Error(err)
	}
}
