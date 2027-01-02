package control

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// A label change is not a replacement. Command lines and login paths stay local.
func kindIdentity(k settings.Kind) string {
	// A detected fallback path has the same identity as its PATH form.
	// Keep explicit commands and custom login paths installation-local.
	if k.Way == settings.WayACP && (k.ID == "antigravity" || k.ID == "gemini") && len(k.Login) == 0 && known.Speaks(k) {
		if a := known.Of(k); a != nil && a.ID == k.ID && filepath.IsAbs(k.Command[0]) {
			if program, err := known.Program(a.Programs[0]); err == nil && filepath.Clean(k.Command[0]) == filepath.Clean(program) {
				k.Command = append([]string{a.Programs[0]}, a.Args...)
			}
		}
	}
	raw, _ := json.Marshal([]any{k.ID, k.Way, withoutHome(k.Command), withoutHome(k.Login)})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// withoutHome has ~ for the home folder. Its name is mostly that of the person, and short enough to be found from a hash.
func withoutHome(words []string) []string {
	said, end := slices.Clone(words), string(filepath.Separator)
	home, err := os.UserHomeDir()
	for i, word := range said {
		if err == nil {
			said[i] = strings.TrimSuffix(strings.ReplaceAll(word+end, home+end, "~"+end), end)
		}
	}
	return said
}

// Account changes invalidate the cached list without changing saved choices.
// Only file metadata is used. Neither paths nor login contents are transmitted.
func kindStamp(k settings.Kind) string {
	h := sha256.New()
	fmt.Fprint(h, kindIdentity(k))
	if len(k.Command) > 0 {
		if printed, err := agents.Print(k, ""); err == nil {
			fmt.Fprint(h, "/", printed.Program, "/", printed.Print)
		}
	}
	home, _ := os.UserHomeDir()
	files := k.Login
	switch k.Way {
	case settings.WayOwn:
		files = []string{filepath.Join(home, ".claude", ".credentials.json")}
	case settings.WayCodex:
		files = []string{filepath.Join(home, ".codex", "auth.json")}
	case settings.WayACP:
		if a := known.Of(k); a != nil && a.ID == "antigravity" && len(k.Login) == 0 {
			dir := filepath.Join(home, ".gemini", "antigravity-cli")
			files = []string{
				filepath.Join(dir, "antigravity-oauth-token"),
				filepath.Join(dir, "settings.json"),
				filepath.Join(dir, "jetski_state.pbtxt"),
			}
		} else if a != nil && a.ID == "gemini" && len(k.Login) == 0 {
			files = []string{filepath.Join(home, ".gemini", "oauth_creds.json")}
		}
	}
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			fmt.Fprintf(h, "/%d/%d", info.ModTime().UnixNano(), info.Size())
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
func (c *Control) catalogKinds(now []protocol.Kind, version int) []protocol.Kind {
	if version < protocol.Catalogs {
		return now
	}
	result := slices.Clone(now)
	for i, k := range result {
		local := settings.KindOf(c.kinds, k.ID)
		if local == nil {
			continue
		}
		result[i].Stamp = kindStamp(*local)
		result[i].Identity = kindIdentity(*local)
		result[i].Adapter = string(local.Way)
		if local.Way == settings.WayOwn {
			result[i].Adapter = protocol.ClaudeCode
		}
		// ACP remains the transport, including for first-class providers.
		// The existing identity digest distinguishes standard commands without
		// adding a new enum that older servers reject.
	}
	return result
}

// Only one read per local agent, even with several product connections.
type observation struct {
	at      time.Time
	stamp   string
	state   protocol.KindState
	result  protocol.Catalog
	waiting map[*catalogScope][]string
}

// A scope binds asynchronous results to one product and one authenticated stream.
// Account catalogs never use a product binding or its outbox.
// Scope access and scheduling happen with the controller lock held.
type catalogScope struct {
	binding     *productLink
	product     string
	runner      string
	back        <-chan struct{}
	catalogs    map[string]*observation
	lastRequest map[string]string
	checks      map[string]bool
}

func (c *Control) probeScope(binding *productLink, product string) *catalogScope {
	if binding != nil {
		if product != "" || !binding.current() {
			return nil
		}
		if binding.catalog == nil || binding.catalog.back != binding.back {
			next := &catalogScope{binding: binding, product: binding.id(), back: binding.back}
			if binding.catalog != nil {
				next.lastRequest = binding.catalog.lastRequest
			}
			binding.catalog = next
		}
		return binding.catalog
	}
	if !c.accountProbeAllowed(product) {
		return nil
	}
	if c.accountCatalogs == nil {
		c.accountCatalogs = map[string]*catalogScope{}
	}
	p := c.accountCatalogs[product]
	if p == nil || p.back != c.back {
		next := &catalogScope{product: product, runner: c.runner, back: c.back}
		if p != nil && p.runner == c.runner {
			next.lastRequest = p.lastRequest
		}
		p = next
		c.accountCatalogs[product] = p
	}
	return p
}

func (c *Control) canProbe(p *catalogScope) bool {
	if p == nil || c.broken != nil || c.ending {
		return false
	}
	if b := p.binding; b != nil {
		return b.current() && b.catalog == p && b.back == p.back && b.version >= protocol.Catalogs && b.status.State == link.Connected && b.record.Approved && !b.record.Disconnecting && b.wanted != nil && b.wanted.Work == protocol.Open
	}
	return p.back == c.back && p.runner == c.runner && c.accountCatalogs[p.product] == p && c.accountProbeAllowed(p.product)
}

func (c *Control) accountProbeAllowed(product string) bool {
	if product == "" || c.awaitingAccountProducts || c.speaks != protocol.AccountPolicy || c.status.State != link.Connected || c.runner == "" || c.settings.Runner != c.runner || !c.legacyProduct(product) || slices.Contains(c.settings.Leaving, product) || c.settings.Product(product) == nil {
		return false
	}
	folder, _ := c.settings.FolderOf(product)
	return folder != "" && slices.ContainsFunc(c.wanted, func(one protocol.ForProduct) bool { return one.ID == product && one.Work == protocol.Open })
}

func (c *Control) catalogReport(p *catalogScope, report protocol.Catalog) {
	if !c.canProbe(p) {
		return
	}
	if p.binding == nil {
		report.Product = p.product
		c.out.Put(report)
	} else {
		p.binding.out.Put(report)
	}
}
func (c *Control) discoverAccountsDue(now time.Time) {
	if c.speaks != protocol.AccountPolicy {
		return
	}
	for id := range c.accountCatalogs {
		if !c.accountProbeAllowed(id) {
			delete(c.accountCatalogs, id)
		}
	}
	for _, product := range c.wanted {
		c.discoverDue(c.probeScope(nil, product.ID), now)
	}
}
func (c *Control) dailyCatalogs() {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-c.life.Done():
			return
		case now := <-tick.C:
			c.mu.Lock()
			for _, p := range c.productLinks {
				c.discoverDue(c.probeScope(p, ""), now)
			}
			c.discoverAccountsDue(now)
			c.mu.Unlock()
		}
	}
}
func (c *Control) discoverDue(p *catalogScope, now time.Time) {
	if !c.canProbe(p) {
		return
	}
	for _, k := range c.kinds {
		if k.On && k.Way != settings.WayReplies {
			c.discoverOne(p, k.ID, "", now)
		}
	}
}
func (c *Control) discoverOne(p *catalogScope, id, request string, now time.Time) {
	if !c.canProbe(p) {
		return
	}
	k := settings.KindOf(c.kinds, id)
	if k == nil || !k.On || k.Way == settings.WayReplies {
		return
	}
	if p.catalogs == nil {
		p.catalogs = map[string]*observation{}
	}
	if c.observations == nil {
		c.observations = map[string]*observation{}
	}
	stamp, state := kindStamp(*k), c.stateOf(id)
	old := c.observations[id]
	if old != nil && old.stamp == stamp && old.state == state {
		if old.waiting != nil {
			if !slices.Contains(old.waiting[p], request) && len(old.waiting[p]) < 64 {
				old.waiting[p] = append(old.waiting[p], request)
			}
			return
		}
		if request != "" && p.lastRequest[id] == request {
			// Replay a lost response on reconnect without another local read.
			report := old.result
			report.Request = request
			c.catalogReport(p, report)
			p.catalogs[id] = old
			return
		}
		interval := 24 * time.Hour
		if old.result.Status == "failed" || old.result.Status == "incomplete" {
			interval = 5 * time.Minute
		}
		if request == "" && now.Sub(old.at) < interval {
			if p.catalogs[id] != old {
				c.catalogReport(p, old.result)
				p.catalogs[id] = old
			}
			return
		}
	}
	generation := int64(1)
	if old != nil {
		generation = old.result.Generation + 1
	}
	o := &observation{stamp: stamp, state: state, at: now, result: protocol.Catalog{Stamp: stamp, Agent: id, Generation: generation}, waiting: map[*catalogScope][]string{p: {request}}}
	c.observations[id] = o
	c.probe(*k, false, false, func(ctx context.Context, job agents.Job, h probeHost) func(bool) {
		result := o.result
		result.Status, result.Why = "failed", "The agent could not report its models. Check its installation and sign-in."
		if d, ok := c.config.Runner.(agents.Discoverer); ok && ctx.Err() == nil {
			inventory, err := d.Discover(ctx, job, h)
			if err == nil && ctx.Err() == nil {
				result.Status, result.Why, result.Inventory, result.Observed = "ready", "", &inventory, time.Now().UnixMilli()
				// Leave room for the longest request and account product IDs.
				// A partial list is never a successful observation.
				result.Request = "0123456789012345678901234567890123456789012345678901234567890123"
				result.Product = strings.Repeat("p", 64)
				if _, err := protocol.Write(result, protocol.AccountPolicy); err != nil {
					result.Status, result.Why, result.Inventory, result.Observed = "incomplete", "The agent returned an incomplete or invalid list.", nil, 0
				}
				result.Request, result.Product = "", ""
			}
		}
		return func(current bool) {
			if c.observations[id] != o {
				return
			}
			if !current {
				delete(c.observations, id)
				return
			}
			o.result = result
			for scope, requests := range o.waiting {
				if !c.canProbe(scope) {
					continue
				}
				if scope.catalogs == nil {
					scope.catalogs = map[string]*observation{}
				}
				if scope.lastRequest == nil {
					scope.lastRequest = map[string]string{}
				}
				for _, req := range requests {
					report := result
					report.Request = req
					c.catalogReport(scope, report)
					if req != "" {
						scope.lastRequest[id] = req
					}
				}
				scope.catalogs[id] = o
			}
			o.waiting = nil
		}
	})
}

// A draft has no chat or parent and cannot ask for a permission. Verify uses
// the ordinary isolated preflight, including a read of the effective settings.
func (c *Control) validateChoice(p *catalogScope, m protocol.ValidateChoice) {
	if !c.canProbe(p) {
		return
	}
	k := settings.KindOf(c.kinds, m.Agent)
	if k == nil || !k.On || k.Way == settings.WayReplies {
		return
	}
	if p.checks == nil {
		p.checks = map[string]bool{}
	}
	if p.checks[m.Request] || len(p.checks) >= 64 {
		return
	}
	p.checks[m.Request] = true
	c.probe(*k, true, false, func(ctx context.Context, job agents.Job, h probeHost) func(bool) {
		result := protocol.Validated{Stamp: kindStamp(job.Kind), Request: m.Request, Agent: m.Agent, Role: m.Role, Why: "The agent could not confirm this model and effort. Check the selected release and your sign-in."}
		if v, ok := c.config.Runner.(agents.Verifier); ok && ctx.Err() == nil {
			job.Policy, job.Role, job.Preflight = m.Policy, m.Role, true
			job.NewRun = func() (string, int64) { return newRun(), 1 }
			confirmed := false
			job.Report = func(r protocol.Runtime) {
				if r.State == "unsupported" && r.Detail != "" {
					result.Why = r.Detail
				}
				confirmed = runtimeConfirmsChoice(m, r)
			}
			if err := v.Verify(ctx, job, h); err == nil && ctx.Err() == nil && confirmed {
				result.Valid, result.Why = true, ""
			}
		}
		return func(current bool) {
			delete(p.checks, m.Request)
			if current && c.canProbe(p) {
				if p.binding == nil {
					result.Product = p.product
					c.out.Put(result)
				} else {
					p.binding.out.Put(result)
				}
			}
		}
	})
}

func runtimeConfirmsChoice(m protocol.ValidateChoice, r protocol.Runtime) bool {
	if r.State != "verified" || r.Provider != m.Agent || r.Role != m.Role || m.Policy == nil || r.Revision != m.Policy.Revision {
		return false
	}
	choice := m.Policy.Choice(m.Agent, m.Role)
	var wantModel string
	var wantModelAny bool
	if choice.Model != nil {
		wantModel = choice.Model.ID
		wantModelAny = wantModel == "" && (choice.Model.Tier != "" || choice.Model.Family != "")
	}
	wantEffort := choice.Effort
	if wantModel == "" && !wantModelAny && wantEffort == "" {
		return r.Model != "" || r.Effort != ""
	}
	if wantModel != "" && r.Model != wantModel {
		return false
	}
	if wantModelAny && r.Model == "" {
		return false
	}
	if wantEffort != "" && r.Effort != wantEffort {
		return false
	}
	return true
}

func (c *Control) probe(kind settings.Kind, validation, loggedOut bool, run func(context.Context, agents.Job, probeHost) func(bool)) {
	if c.probes == nil {
		c.probes = make(chan struct{}, 2)
	}
	slots := c.probes
	if validation {
		// One complete draft (three roles) can run alongside a daily refresh.
		if c.validations == nil {
			c.validations = make(chan struct{}, 3)
		}
		slots = c.validations
	}
	s := c.settings
	box := c.sandbox(s)
	state := c.stateOf(kind.ID)
	stamp := kindStamp(kind)
	c.working.Go(func() {
		ctx, cancel := context.WithTimeout(c.life, 15*time.Second)
		defer cancel()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
		}
		if state == protocol.NeedsLogin && !loggedOut || state == protocol.CantStart || agents.Keeps(kind, s, box, "") != nil {
			cancel()
		}
		if kind.Way != settings.WayOwn {
			if _, ok := c.config.Runner.(agents.Tester); ok {
				current, err := agents.Print(kind, box)
				if err != nil || kind.Tested == nil || *kind.Tested != current {
					cancel()
				}
			}
		}
		folder, err := os.MkdirTemp("", "outpost-models-")
		if err != nil {
			cancel()
		} else {
			defer sandbox.Remove(folder)
		}
		s.Prompt = ""
		s.Browser.Use = protocol.Never
		job := agents.Job{Start: "models", Kind: kind, Settings: s, Sandbox: box, Product: protocol.Product{ID: "models", Name: "Model discovery"}, Folder: folder, Project: folder, Only: true, Preflight: true}
		finish := run(ctx, job, probeHost{s})
		c.mu.Lock()
		defer c.mu.Unlock()
		current := settings.KindOf(c.kinds, kind.ID)
		finish(current != nil && current.On && kindStamp(*current) == stamp && c.stateOf(kind.ID) == state)
	})
}

type probeHost struct{ s settings.Settings }

func (probeHost) Ask(context.Context, protocol.Asked, string, string, ...protocol.Why) (agents.Answer, error) {
	return agents.Answer{}, agents.ErrNotAllowed
}
func (probeHost) AskAddress(context.Context, protocol.Asked, string, string) (agents.Answer, error) {
	return agents.Answer{}, agents.ErrNotAllowed
}
func (probeHost) AskLogins(context.Context, []string, string, string, ...protocol.Why) (agents.Answer, error) {
	return agents.Answer{}, agents.ErrNotAllowed
}
func (probeHost) Choose(context.Context) (protocol.Choice, error)  { return "", agents.ErrCantAsk }
func (probeHost) NewKey(context.Context) (string, error)           { return "", errors.New("no chat") }
func (probeHost) Needs(protocol.Need, time.Time, ...string) func() { return func() {} }
func (h probeHost) May() settings.Settings                         { return h.s }
func (probeHost) Project(string) error                             { return errors.New("no project") }
func (probeHost) Running(string)                                   {}
func (probeHost) Working(bool)                                     {}
func (probeHost) Left(bool)                                        {}
func (probeHost) Page(func() error)                                {}
func (probeHost) Helpers() []settings.Kind                         { return nil }
func (probeHost) Help(context.Context, string, string, string) (string, error) {
	return "", errors.New("no delegation")
}
func (probeHost) Wake()                        {}
func (probeHost) Reconnected() <-chan struct{} { return nil }
func (probeHost) Interrupted() <-chan struct{} { return nil }
func (probeHost) Notified() <-chan struct{}    { return nil }
func (probeHost) Log(string, ...any)           {}
func (probeHost) Refused(string)               {}
