package control

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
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
	c.discoverDue(p, now)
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
	if got := p.catalogs["codex"].result; got.Status != "ready" || got.Observed == 0 || got.Generation != 1 {
		t.Fatalf("no successful observation: %+v", got)
	}
	p.catalogs = nil
	c.received(p, protocol.RefreshModels{Request: "once", Agents: []string{"codex"}})
	c.working.Wait()
	if len(runner.reads) != 0 || p.catalogs["codex"].result.Generation != 1 {
		t.Fatal("repeated a request after reconnect")
	}
	c.discoverDue(p, now.Add(23*time.Hour))
	c.working.Wait()
	if len(runner.reads) != 0 {
		t.Fatal("early refresh")
	}
	c.discoverDue(p, now.Add(24*time.Hour))
	c.working.Wait()
	if len(runner.reads) != 1 || p.catalogs["codex"].result.Generation != 2 {
		t.Fatal("daily read missing")
	}
	p.wanted.Work = protocol.Paused
	c.discoverDue(p, now.Add(48*time.Hour))
	c.working.Wait()
	if len(runner.reads) != 1 {
		t.Fatal("paused read")
	}
	p.wanted.Work = protocol.Open
	c.discoverDue(p, now.Add(48*time.Hour))
	c.working.Wait()
	if len(runner.reads) != 2 {
		t.Fatal("overdue read missing")
	}
	p.catalogs[k.ID].result.Status = "failed"
	c.discoverDue(p, now.Add(48*time.Hour+5*time.Minute))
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
	c.discoverDue(p, time.Now())
	for _, role := range []protocol.Role{protocol.ChatRole, protocol.PlanningRole, protocol.ExecutionRole} {
		c.validateChoice(p, protocol.ValidateChoice{Request: string(role), Agent: k.ID, Role: role, Policy: testPolicy(2, "low")})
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
	if len(p.checks) != 0 || len(c.observations) != 0 {
		t.Fatalf("leaked stale work: %v %v", p.checks, c.observations)
	}
}
