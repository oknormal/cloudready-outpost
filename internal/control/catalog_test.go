package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

type inventoryRunner struct {
	agents.None
	reads chan agents.Job
	gate  chan struct{}
}

func (r inventoryRunner) Discover(ctx context.Context, j agents.Job, h agents.Host) (protocol.Inventory, error) {
	r.reads <- j
	select {
	case <-ctx.Done():
		return protocol.Inventory{}, ctx.Err()
	case <-r.gate:
	}
	return protocol.Inventory{Models: []protocol.ModelEntry{{ID: "example"}}}, nil
}

// The fake Codex runner needs a supported configuration before a probe can
// reach it. macOS only sandboxes commands, so it refuses a boxed Codex agent.
func catalogTestSettings(t *testing.T) settings.Settings {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	s := settings.Defaults()
	if runtime.GOOS == "darwin" {
		s.Sandbox = protocol.SandboxOff
	}
	return s
}

func TestInventoryBeforeChatDailyAndOnDemand(t *testing.T) {
	runner := inventoryRunner{reads: make(chan agents.Job, 10), gate: make(chan struct{})}
	k := settings.Kind{ID: "codex", Name: "Codex", On: true, Way: settings.WayCodex, Can: protocol.Can{Asks: protocol.Does}}
	c := &Control{life: t.Context(), config: Config{Runner: runner}, settings: catalogTestSettings(t), kinds: []settings.Kind{k}, productLinks: map[string]*productLink{}}
	p := &productLink{control: c, version: protocol.Catalogs, out: link.NewOutbox(), wanted: &protocol.ForProduct{ID: "product", Work: protocol.Open}, status: link.Status{State: link.Connected}}
	p.record.Approved, p.record.Credential, p.record.Product.ID = true, "fixture", "product"
	c.productLinks[p.id()] = p
	now := time.Now()
	c.mu.Lock()
	c.discoverDue(c.probeScope(p, ""), now)
	c.received(p, protocol.RefreshModels{Request: "once", Agents: []string{"codex"}})
	c.mu.Unlock()
	close(runner.gate)
	c.working.Wait()
	if len(runner.reads) != 1 {
		t.Fatalf("expected one read without a chat, got %d", len(runner.reads))
	}
	job := <-runner.reads
	if job.Address != "" || job.Tools != nil || job.Folder == "" || job.Settings.Prompt != "" || !job.Only {
		t.Fatal("unsafe discovery job")
	}
	if got := p.catalog.catalogs["codex"].result; got.Status != "ready" || got.Observed == 0 || got.Generation != 1 {
		t.Fatalf("no successful observation: %+v", got)
	}
	p.catalog.catalogs = nil
	c.received(p, protocol.RefreshModels{Request: "once", Agents: []string{"codex"}})
	c.working.Wait()
	if len(runner.reads) != 0 || p.catalog.catalogs["codex"].result.Generation != 1 {
		t.Fatal("repeated a request after reconnect")
	}
	c.discoverDue(c.probeScope(p, ""), now.Add(23*time.Hour))
	c.working.Wait()
	if len(runner.reads) != 0 {
		t.Fatal("early refresh")
	}
	c.discoverDue(c.probeScope(p, ""), now.Add(24*time.Hour))
	c.working.Wait()
	if len(runner.reads) != 1 || p.catalog.catalogs["codex"].result.Generation != 2 {
		t.Fatal("daily read missing")
	}
	p.wanted.Work = protocol.Paused
	c.discoverDue(c.probeScope(p, ""), now.Add(48*time.Hour))
	c.working.Wait()
	if len(runner.reads) != 1 {
		t.Fatal("paused read")
	}
	p.wanted.Work = protocol.Open
	c.discoverDue(c.probeScope(p, ""), now.Add(48*time.Hour))
	c.working.Wait()
	if len(runner.reads) != 2 {
		t.Fatal("overdue read missing")
	}
	p.catalog.catalogs[k.ID].result.Status = "failed"
	c.discoverDue(c.probeScope(p, ""), now.Add(48*time.Hour+5*time.Minute))
	c.working.Wait()
	if len(runner.reads) != 3 {
		t.Fatal("failed check suppressed until tomorrow")
	}
}

func TestCatalogStampFollowsAccountNotLabel(t *testing.T) {
	path := t.TempDir() + "/login"
	k := settings.Kind{ID: "quill", Name: "Quill", Way: settings.WayACP, Login: []string{path}}
	stamp, key := kindStamp(k), kindIdentity(k)
	k.Name = "New label"
	if stamp != kindStamp(k) || key != kindIdentity(k) {
		t.Fatal("rename changed identity")
	}
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if stamp == kindStamp(k) || key != kindIdentity(k) {
		t.Fatal("account cache and durable identity were not separated")
	}
}

func TestAntigravityCatalogStampIgnoresRuntimeWrites(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(filepath.Join(dir, "brain"), 0o700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(dir, "antigravity-oauth-token")
	if err := os.WriteFile(token, []byte("token-1"), 0o600); err != nil {
		t.Fatal(err)
	}
	k := settings.Kind{ID: "antigravity", Name: "Antigravity CLI", Way: settings.WayACP, Command: []string{"agy", "acp"}}
	before := kindStamp(k)
	// Runtime files written by agy acp (including during Discover itself) must not invalidate the catalog stamp.
	if err := os.WriteFile(filepath.Join(dir, "cli.log"), []byte("log"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "conversation_summaries.db-wal"), []byte("wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "brain", "step.txt"), []byte("step"), 0o600); err != nil {
		t.Fatal(err)
	}
	if after := kindStamp(k); after != before {
		t.Fatal("runtime writes inside ~/.gemini/antigravity-cli changed Antigravity catalog stamp")
	}
	// Changing the OAuth token must invalidate the catalog stamp.
	if err := os.WriteFile(token, []byte("token-2-longer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if after := kindStamp(k); after == before {
		t.Fatal("changing antigravity-oauth-token did not change Antigravity catalog stamp")
	}
}

type validationRunner struct {
	inventoryRunner
	checks  chan protocol.Role
	release chan struct{}
}

func (r validationRunner) Verify(ctx context.Context, j agents.Job, h agents.Host) error {
	r.checks <- j.Role
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.release:
	}
	j.Report(protocol.Runtime{Model: "test-model", Effort: "low", Role: j.Role, Provider: j.Kind.ID, State: "verified", Revision: j.Policy.Revision})
	return nil
}

func TestThreeValidationsDuringDiscoveryAndStaleCleanup(t *testing.T) {
	runner := validationRunner{inventoryRunner{reads: make(chan agents.Job, 3), gate: make(chan struct{})}, make(chan protocol.Role, 3), make(chan struct{})}
	k := settings.Kind{ID: "codex", Name: "Codex", On: true, Way: settings.WayCodex, Can: protocol.Can{Asks: protocol.Does}}
	c := &Control{life: t.Context(), config: Config{Runner: runner}, settings: catalogTestSettings(t), kinds: []settings.Kind{k}, productLinks: map[string]*productLink{}}
	p := &productLink{control: c, version: protocol.Catalogs, out: link.NewOutbox(), wanted: &protocol.ForProduct{ID: "product", Work: protocol.Open}, status: link.Status{State: link.Connected}}
	p.record.Approved, p.record.Credential, p.record.Product.ID = true, "fixture", "product"
	c.productLinks[p.id()] = p
	c.mu.Lock()
	c.discoverDue(c.probeScope(p, ""), time.Now())
	for _, role := range []protocol.Role{protocol.ChatRole, protocol.PlanningRole, protocol.ExecutionRole} {
		c.validateChoice(c.probeScope(p, ""), protocol.ValidateChoice{Request: string(role), Agent: k.ID, Role: role, Policy: testPolicy(2, "low")})
	}
	c.mu.Unlock()
	for range 3 {
		select {
		case <-runner.checks:
		case <-time.After(3 * time.Second):
			t.Fatal("blocked behind discovery or other roles")
		}
	}
	c.mu.Lock()
	c.kinds[0].On = false
	c.mu.Unlock()
	close(runner.release)
	close(runner.gate)
	c.working.Wait()
	if len(p.catalog.checks) != 0 || len(c.observations) != 0 {
		t.Fatalf("leaked stale work: %v %v", p.catalog.checks, c.observations)
	}
}

func accountCatalogControl(t *testing.T, runner agents.Runner) *Control {
	t.Helper()
	s := catalogTestSettings(t)
	s.Runner, s.Sandbox = "operator", protocol.SandboxOff
	s.Products = []settings.Product{
		{ID: "one", Name: "One", Folder: t.TempDir(), Others: protocol.No},
		{ID: "two", Name: "Two", Folder: t.TempDir(), Others: protocol.No},
	}
	k := settings.Kind{ID: "codex", Name: "Codex", On: true, Way: settings.WayCodex, Can: protocol.Can{Asks: protocol.Does}}
	return &Control{life: t.Context(), config: Config{Runner: runner}, settings: s, kinds: []settings.Kind{k},
		runner: s.Runner, speaks: protocol.AccountPolicy, back: make(chan struct{}), out: link.NewOutbox(),
		wanted: []protocol.ForProduct{{ID: "one", Work: protocol.Open}, {ID: "two", Work: protocol.Open}}, status: link.Status{State: link.Connected}, productLinks: map[string]*productLink{}}
}

func TestAccountCatalogUsesLocalConsentWithoutSharingOrSandbox(t *testing.T) {
	runner := inventoryRunner{reads: make(chan agents.Job, 10), gate: make(chan struct{})}
	c := accountCatalogControl(t, runner)
	now := time.Now()
	c.mu.Lock()
	c.discoverAccountsDue(now)
	c.received(nil, protocol.RefreshModels{Product: "one", Request: "manual", Agents: []string{"codex"}})
	c.mu.Unlock()
	close(runner.gate)
	c.working.Wait()
	if len(runner.reads) != 1 {
		t.Fatalf("two products must share one local read: %d", len(runner.reads))
	}
	job := <-runner.reads
	if job.By != "" || job.Sandbox != protocol.SandboxOff || !job.Only || !job.Preflight || job.Tools != nil || job.Address != "" || job.Settings.Prompt != "" || job.Settings.Browser.Use != protocol.Never {
		t.Fatal("probe gained work or guest permissions", job)
	}
	for _, id := range []string{"one", "two"} {
		p := c.accountCatalogs[id]
		if p == nil || p.binding != nil || !c.canProbe(p) || p.catalogs["codex"].result.Status != "ready" {
			t.Fatal("missing account product", id)
		}
	}
	old := c.accountCatalogs["one"]
	close(c.back)
	c.back = make(chan struct{})
	c.mu.Lock()
	c.received(nil, protocol.RefreshModels{Product: "one", Request: "manual", Agents: []string{"codex"}})
	c.mu.Unlock()
	c.working.Wait()
	if len(runner.reads) != 0 || c.accountCatalogs["one"] == old || c.canProbe(old) {
		t.Fatal("reconnect replay read again or accepted an old scope")
	}
	c.mu.Lock()
	c.discoverAccountsDue(now.Add(24 * time.Hour))
	c.mu.Unlock()
	c.working.Wait()
	if len(runner.reads) != 1 {
		t.Fatal("daily account refresh missing")
	}
}

func TestAccountCatalogRejectsUnknownDeniedAndPairedProducts(t *testing.T) {
	runner := inventoryRunner{reads: make(chan agents.Job, 10), gate: make(chan struct{})}
	c := accountCatalogControl(t, runner)
	if c.probeScope(nil, "unknown") != nil || len(c.accountCatalogs) != 0 {
		t.Fatal("arbitrary product allocated a scope")
	}
	for _, change := range []func(){
		func() { c.settings.Products[0].Folder = "" },
		func() { c.settings.Runner = "different" },
		func() { c.wanted[0].Work = protocol.Paused },
		func() { c.awaitingAccountProducts = true },
		func() { c.settings.Leaving = []string{"one"} },
		func() { c.speaks = protocol.Naming },
		func() {
			c.productLinks["one"] = &productLink{record: settings.ProductBinding{ProductConnection: settings.ProductConnection{Product: protocol.Product{ID: "one"}, Credential: "fixture"}}}
		},
	} {
		c = accountCatalogControl(t, runner)
		change()
		if c.probeScope(nil, "one") != nil {
			t.Fatal("denied product could discover")
		}
	}
	if len(runner.reads) != 0 {
		t.Fatal("denied request launched discovery")
	}
}

func TestAccountCallbacksRecheckConnectionAndProductGrant(t *testing.T) {
	for _, scenario := range []string{"disconnect", "reconnect", "revoke", "paired", "operator"} {
		t.Run(scenario, func(t *testing.T) {
			runner := validationRunner{inventoryRunner{reads: make(chan agents.Job, 3), gate: make(chan struct{})}, make(chan protocol.Role, 3), make(chan struct{})}
			c := accountCatalogControl(t, runner)
			c.mu.Lock()
			p := c.probeScope(nil, "one")
			c.discoverDue(p, time.Now())
			c.received(nil, protocol.ValidateChoice{Product: "one", Request: "check", Agent: "codex", Role: protocol.ChatRole, Policy: testPolicy(1, "low")})
			c.mu.Unlock()
			select {
			case <-runner.checks:
			case <-time.After(time.Second):
				t.Fatal("validation did not begin")
			}
			c.mu.Lock()
			switch scenario {
			case "disconnect":
				c.status.State = link.LoggedOut
			case "reconnect":
				close(c.back)
				c.back = make(chan struct{})
			case "revoke":
				c.wanted = nil
			case "paired":
				c.productLinks["one"] = &productLink{record: settings.ProductBinding{ProductConnection: settings.ProductConnection{Product: protocol.Product{ID: "one"}, Credential: "fixture"}}}
			case "operator":
				c.runner = "different"
			}
			c.mu.Unlock()
			close(runner.release)
			close(runner.gate)
			c.working.Wait()
			if c.canProbe(p) || len(p.catalogs) != 0 || len(p.checks) != 0 {
				t.Fatal("stale result survived")
			}
			// An empty outbox returns immediately; a leaked response would hang.
			done := make(chan struct{})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go func() { c.out.Empty(ctx); close(done) }()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("stale response reached account outbox")
			}
		})
	}
}

// These are also fixtures for CloudReady's shared agent-identity reader.
func TestKnownACPWireIdentity(t *testing.T) {
	for _, tc := range []struct{ id, program, flag, hash string }{
		{"antigravity", "agy", "acp", "402e463e1912be98bef04225de6dcabeb8f87317ba3dd0b9d520e5908dfd0100"},
		{"gemini", "gemini", "--acp", "b16ba3bd3e3f3e03aee9125f597cb3ff43f1fb58670098b460199b1bf6ec9c88"},
	} {
		k := settings.Kind{ID: tc.id, Way: settings.WayACP, Command: []string{tc.program, tc.flag}, Login: []string{}}
		c := Control{kinds: []settings.Kind{k}}
		old := []protocol.Kind{{ID: tc.id}}
		if got := c.catalogKinds(old, protocol.Catalogs-1); got[0].Identity != "" || got[0].Adapter != "" {
			t.Fatal(got)
		}
		got := c.catalogKinds(old, protocol.Catalogs)[0]
		if got.Identity != tc.hash || got.Adapter != "acp" {
			t.Fatal(got)
		}
		k.Command = append(k.Command, "--custom")
		if kindIdentity(k) == tc.hash {
			t.Fatal("custom command promoted")
		}
	}
}

func TestTheIdentityOfAnAgentHasNoHomeFolder(t *testing.T) {
	var sent []string
	for _, name := range []string{"nora.smith", "sam"} {
		home := filepath.Join(t.TempDir(), name)
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		for _, command := range [][]string{
			{filepath.Join(home, ".local", "bin", "quill"), "acp", "--settings=" + filepath.Join(home, "quill.json"), "--in", home},
			{filepath.Join(home, ".local", "bin", "quill"), "acp", "--settings=" + filepath.Join(home, "other.json"), "--in", home},
			{home + "s/quill"},
		} {
			sent = append(sent, kindIdentity(settings.Kind{ID: "quill", Way: settings.WayACP, Command: command, Login: []string{filepath.Join(home, ".quill")}}))
		}
	}
	if sent[0] != sent[3] || sent[1] != sent[4] {
		t.Error("the same agent is another one in another home folder")
	}
	if sent[0] == sent[1] || sent[2] == sent[5] {
		t.Error("different commands are the same")
	}
}

func TestValidateChoiceMatchesRequestedFieldsAndSupportsModelOnly(t *testing.T) {
	check := func(choice protocol.RoleChoice, reported protocol.Runtime) bool {
		pol := &protocol.Policy{
			Schema:   2,
			Revision: 4,
			Blocks:   []protocol.ModelBlock{},
			Providers: map[string]map[protocol.Role]protocol.RoleChoice{
				"acp-agent": {protocol.ChatRole: choice},
			},
		}
		reported.Provider = "acp-agent"
		reported.Role = protocol.ChatRole
		reported.Revision = 4
		return runtimeConfirmsChoice(protocol.ValidateChoice{Request: "req_1", Agent: "acp-agent", Role: protocol.ChatRole, Policy: pol}, reported)
	}

	if !check(protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "acp-pro"}}, protocol.Runtime{State: "verified", Model: "acp-pro"}) {
		t.Fatal("model-only choice on effort-less agent should validate")
	}
	if check(protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "acp-pro"}, Effort: "high"}, protocol.Runtime{State: "verified", Model: "acp-pro"}) {
		t.Fatal("effort requested on effort-less agent must fail")
	}
	if check(protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "acp-pro"}}, protocol.Runtime{State: "verified", Model: "acp-default", Effort: "low"}) {
		t.Fatal("model mismatch must fail")
	}
	if check(protocol.RoleChoice{Effort: "high"}, protocol.Runtime{State: "verified", Model: "acp-default", Effort: "low"}) {
		t.Fatal("effort mismatch must fail")
	}
	if !check(protocol.RoleChoice{Model: &protocol.ModelChoice{Family: "gpt-codex"}, Effort: "low"}, protocol.Runtime{State: "verified", Model: "gpt-6.3-codex", Effort: "low"}) {
		t.Fatal("family choice with observed model and matching effort should validate")
	}
	if !check(protocol.RoleChoice{}, protocol.Runtime{State: "verified", Model: "acp-default"}) {
		t.Fatal("empty choice with observed model should validate")
	}
	if check(protocol.RoleChoice{}, protocol.Runtime{State: "verified"}) {
		t.Fatal("empty choice with neither model nor effort must fail")
	}
}

// keyring is an agent with its login in one that can be closed.
type keyring struct {
	agents.None
	open  atomic.Bool
	tries atomic.Int32
}

func (r *keyring) Discover(context.Context, agents.Job, agents.Host) (protocol.Inventory, error) {
	r.tries.Add(1)
	if !r.open.Load() {
		return protocol.Inventory{}, errors.New("nobody is logged in")
	}
	return protocol.Inventory{}, nil
}

func TestALoginThatCanOnlyBeReadLater(t *testing.T) {
	runner := &keyring{}
	c := accountCatalogControl(t, runner)
	c.doing, c.versions, c.changed, c.status = map[string]doing{}, map[string]string{}, make(chan struct{}), link.Status{State: link.Connecting}
	c.config.Look, c.config.Journal = func(context.Context, settings.Kind) (string, error) { return "", nil }, journal.Open(filepath.Join(t.TempDir(), "log"))
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c.kinds[0].Command, c.kinds[0].Tested = []string{program}, &settings.Tested{}
	fails := func(after time.Duration) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.began = time.Now().Add(-after)
		c.came(&agent{kind: c.kinds[0]}, &agents.Failure{Reason: protocol.NotLoggedIn})
	}
	looks := func(after time.Duration, tries int32, want protocol.KindState) {
		t.Helper()
		c.mu.Lock()
		c.began = time.Now().Add(-after)
		c.mu.Unlock()
		for range 2 {
			c.looksAt(t.Context(), c.kinds[0])
			c.working.Wait()
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if is := c.stateOf("codex"); runner.tries.Load() != tries || is != want {
			t.Errorf("after %s it is %s, with %d tries", after, is, runner.tries.Load())
		}
	}
	fails(10 * time.Second)
	looks(30*time.Second, 0, protocol.NeedsLogin)
	looks(2*time.Minute, 1, protocol.NeedsLogin)
	runner.open.Store(true)
	looks(4*time.Minute, 1, protocol.NeedsLogin)
	looks(6*time.Minute, 2, protocol.Ready)

	c.late = nil
	fails(time.Hour) // somebody logged out
	looks(2*time.Hour, 2, protocol.NeedsLogin)
	c.kinds[0].Tested = nil // nobody has logged in yet
	fails(10 * time.Second)
	looks(2*time.Hour, 2, protocol.NeedsLogin)
}
