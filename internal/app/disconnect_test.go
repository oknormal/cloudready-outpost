package app

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// pair connects a product with a key of its own, as a code from CloudReady does. Each has a CloudReady of its own here, because that only knows one key.
func (r *trial) pair(id, name string) *fake.Server {
	r.t.Helper()
	server := fake.NewServer(r.t)
	server.RunBy("product_connection")
	server.Has(protocol.ForProduct{ID: id, Name: name, Others: protocol.Nobody})
	folder := filepath.Join(filepath.Dir(r.Folder), id)
	os.Mkdir(folder, 0o700)
	if _, err := r.Store.Change(func(s *settings.Settings) error { s.Give(id, name, folder); return nil }); err != nil {
		r.t.Fatal(err)
	}
	unlock, err := r.Store.LockProductConnections()
	if err != nil {
		r.t.Fatal(err)
	}
	defer unlock()
	product := protocol.Product{ID: id, Name: name}
	pending, _, err := r.Store.StageProductConnection(server.URL, "AB3CD-EF5GH", product, folder, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.Store.PromoteProductConnection(pending, protocol.PairedAs{Product: product, Computer: "computer_" + id}); err != nil {
		r.t.Fatal(err)
	}
	server.Know(pending.Credential)
	return server
}

// left says whether CloudReady heard that the computer isn't connected to the product any more.
func left(server *fake.Server, id string) bool {
	return slices.Contains(server.Got(), protocol.FromComputer(protocol.Leave{Product: id}))
}

func (r *trial) binding(id string) settings.ProductConnection {
	r.t.Helper()
	products, err := r.connected()
	i := slices.IndexFunc(products, func(p settings.ProductBinding) bool { return p.Product.ID == id })
	if err != nil || i < 0 {
		r.t.Fatal(id, " isn't connected: ", err)
	}
	return products[i].ProductConnection
}

func (r *trial) keys() (names string) {
	r.t.Helper()
	products, err := r.connected()
	if err != nil {
		r.t.Fatal(err)
	}
	return r.called(products)
}

// impatient is for a CloudReady that doesn't answer.
func impatient(t *testing.T) {
	before := leaving
	leaving = time.Second / 2
	t.Cleanup(func() { leaving = before })
}

func TestUninstallDisconnectsProducts(t *testing.T) {
	r := set(t)
	shop, blog := r.pair("prod_shop", "Shop"), r.pair("prod_blog", "Blog")
	r.must("start")
	shop.Connected(1)
	blog.Connected(1)
	said := r.must("uninstall")
	if !left(shop, "prod_shop") || !left(blog, "prod_blog") || strings.Contains(said, "couldn't be told") {
		t.Errorf("a product is still connected in CloudReady:\n%s", said)
	}
	if _, err := os.Stat(r.Store.Folder); err == nil {
		t.Error("the folder of Outpost is still there")
	}
}

func TestUninstallNamesProductsThatStayConnected(t *testing.T) {
	impatient(t)
	r := set(t)
	r.pair("prod_shop", "Shop")
	r.pair("prod_blog", "Blog")
	// Nothing runs that could tell CloudReady
	has(t, r.must("uninstall"), "couldn't be told", `Press "Disconnect" at this computer in CloudReady, under Outposts in the settings of Blog and Shop.`)

	r = set(t)
	shop, blog := r.pair("prod_shop", "Shop"), r.pair("prod_blog", "Blog")
	r.must("start")
	shop.Connected(1)
	blog.Connected(1)
	blog.Refuse(func(*http.Request) int { return http.StatusBadGateway })
	blog.Drop()
	has(t, r.must("uninstall"), "couldn't be told", "in the settings of Blog.")
	if !left(shop, "prod_shop") {
		t.Error("Shop is still connected in CloudReady")
	}
}

func TestLogoutDisconnectsProductsAfterAQuestion(t *testing.T) {
	r := set(t)
	shop := r.pair("prod_shop", "Shop")
	if said, err := r.do("logout"); err == nil || !strings.Contains(err.Error(), "still connected to Shop") || strings.Contains(said, "isn't logged in") {
		t.Errorf("nothing runs that could tell CloudReady: %v\n%s", err, said)
	}
	r.must("start")
	shop.Connected(1)

	r.Desktop = ask.Nobody{}
	if _, err := r.do("logout"); err == nil || !strings.Contains(err.Error(), "still connected to Shop") {
		t.Errorf("nobody was asked: %v", err)
	}
	r.Desktop = r.person
	r.person.Answers <- ask.No
	if _, err := r.do("logout"); err == nil || r.keys() != "Shop" || left(shop, "prod_shop") {
		t.Errorf("disconnected after a no: %v", err)
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("logout"), "disconnected from Shop", "folders and the permissions stay")
	if r.keys() != "" || !left(shop, "prod_shop") {
		t.Error("Shop is still connected")
	}
	has(t, r.must("logout"), "isn't logged in")
}

func TestLogoutOfAnAccountAndProducts(t *testing.T) {
	impatient(t)
	r := installed(t)
	blog := r.pair("prod_blog", "Blog")
	if err := r.Store.ChangeProductBinding(r.binding("prod_blog"), func(b *settings.ProductBinding) { b.Approved = true }); err != nil {
		t.Fatal(err)
	}
	r.must("limit", "5") // has it read what is connected
	blog.Connected(1)
	blog.Send(protocol.Start{Start: "start_1", Chat: "chat_1", Product: protocol.Product{ID: "prod_blog", Name: "Blog"}, By: protocol.Person{ID: "start_1", Name: "Product"},
		Key: fake.Key, Lasts: 600_000, Agent: protocol.ClaudeCode, Browser: protocol.ForBrowser{Mode: protocol.BrowserOff}})
	agent := r.Runner.(*fake.Runner).Agent(t, 1)
	r.person.Answers <- ask.No
	before := time.Now()
	if said, err := r.do("logout"); err == nil || !strings.Contains(err.Error(), "still connected to Blog") || !strings.Contains(said, "is logged out") {
		t.Errorf("%v\n%s", err, said)
	}
	if took := time.Since(before); took > 20*time.Second {
		t.Errorf("it waited %s for an agent that nobody stops", took)
	}
	r.loggedOut()
	if agent.Ctx.Err() != nil {
		t.Error("the agent of Blog was stopped")
	}
	if r.server.Known() != "" || blog.Known() == "" || r.keys() != "Blog" {
		t.Error("it isn't only the account that is logged out")
	}

	blog.Refuse(func(*http.Request) int { return http.StatusBadGateway })
	blog.Drop()
	r.person.Answers <- ask.Yes
	has(t, r.must("logout"), "couldn't be told yet", "in the settings of Blog.")
	blog.Refuse(nil)
	fake.Eventually(t, "it is told later", func() bool { return left(blog, "prod_blog") && r.keys() == "" })
}

// Such as with a full disk. Whoever cuts this computer off has to hear that it isn't.
func TestLogoutSaysWhatIsStillConnected(t *testing.T) {
	impatient(t)
	r := set(t)
	shop := r.pair("prod_shop", "Shop")
	r.must("start")
	shop.Connected(1)
	lock := filepath.Join(r.Store.Folder, "product-credentials.lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(lock) })
	r.person.Answers <- ask.Yes
	if said, err := r.do("logout"); err == nil || !strings.Contains(err.Error(), "still connected to Shop: ") || strings.Contains(said, "disconnected from") || r.keys() != "Shop" {
		t.Errorf("%v\n%s", err, said)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("logout"), "disconnected from Shop")
}

func TestFoldersSayWhoCanUseAProduct(t *testing.T) {
	r := set(t)
	r.pair("prod_shop", "Shop")
	r.pair("prod_blog", "Blog")
	if err := r.Store.ChangeProductBinding(r.binding("prod_blog"), func(b *settings.ProductBinding) { b.Approved = true }); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"status", "folder"} {
		said := r.must(command)
		has(t, said, "prod_shop, for nobody until you allow it", "prod_blog, for its members in CloudReady")
		if strings.Contains(said, "only for you") {
			t.Errorf("%s: %s", command, said)
		}
	}
}
