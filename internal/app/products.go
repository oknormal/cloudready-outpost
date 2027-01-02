package app

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/background"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

var pairingCode = regexp.MustCompile(`^[A-Za-z0-9]{5}-?[A-Za-z0-9]{5}$`)

var errStopped = errors.New("Outpost isn't running. Start it with: outpost start")

// settling is how long CloudReady has to answer about a connection. Each request of Outpost for that ends by itself before.
var settling = 90 * time.Second

// products shows what this computer is connected to, and connects, allows or disconnects one product. The window has the same under Products and Permissions.
// It asks before anybody is let in and before anything ends, because an agent can have run it.
func (a App) products(ctx context.Context, arguments []string) error {
	var do, about, folder, named string
	one := func(name string) func(string) error {
		return func(value string) error {
			if do != "" {
				return errors.New("only one of these can be done at a time")
			}
			if do, about = name, strings.TrimSpace(value); about == "" {
				return errors.New("it is empty")
			}
			return nil
		}
	}
	if _, err := a.flags("products", arguments, func(set *flag.FlagSet) {
		set.Func("connect", "Connect this computer to a product, with the pairing code from CloudReady", one("connect"))
		set.StringVar(&folder, "folder", "", "The folder of the product for --connect, such as ~/products/shop. Without it, you are asked")
		set.Func("allow", "Allow people of a product to run agents on this computer, by the name of the product", one("allow"))
		set.Func("revoke", "Take that back. Their agents stop", one("revoke"))
		set.Func("disconnect", "Disconnect a product. Its agents stop, and your files stay", one("disconnect"))
		set.Func("new-key", "Replace the key of a product, with the replacement code from CloudReady", one("new-key"))
		set.StringVar(&named, "product", "", "The product for --new-key, by its name. It can be left out when there is only one")
		set.Func("upgrade", "Give a product a key of its own, in place of your account", one("upgrade"))
	}); err != nil {
		return err
	}
	switch {
	case folder != "" && do != "connect":
		return errors.New("--folder is for --connect. To change the folder of a product, run: outpost folder --product <name> <path>")
	case named != "" && do != "new-key":
		return errors.New("--product is for --new-key")
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM) // so that nothing stays half done when the person ends it
	defer stop()
	switch do {
	case "connect":
		return a.connectProduct(ctx, about, folder)
	case "":
		return a.listProducts()
	}
	s, running, err := a.connections()
	if err != nil {
		return err
	}
	all := linkedIn(s)
	if do == "new-key" {
		about, named = named, about // the code
		if about == "" {            // one without a key has none to replace
			all = slices.DeleteFunc(all, func(p linked) bool { return p.access == nil || !p.access.Active })
		}
	}
	p, err := find(all, about)
	if err != nil {
		return err
	}
	if !running {
		return errStopped
	}
	switch do {
	case "allow":
		return a.allowProduct(ctx, p, all)
	case "revoke":
		return a.revokeProduct(p, all)
	case "disconnect":
		return a.disconnectProduct(ctx, p)
	case "new-key":
		return a.replaceKey(ctx, p, named)
	}
	return a.upgradeProduct(ctx, p)
}

// linked is a product that this computer is connected to. Without access, that is over the account and not with a key of its own.
type linked struct {
	id, name, folder string
	access           *control.ProductAccess
}

// connections gives what the Outpost that runs says, and without one what is known all the same.
func (a App) connections() (s control.State, running bool, err error) {
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if err == nil && said.State.Broken != "" {
		err = errors.New(said.State.Broken)
	}
	if !errors.Is(err, local.ErrNotRunning) {
		return said.State, err == nil, err
	}
	now, err := a.Store.Load()
	if errors.Is(err, settings.ErrNone) {
		return control.State{}, false, nil
	}
	if err != nil {
		return s, false, err
	}
	credential, err := a.Store.Credential()
	if err != nil {
		return s, false, err
	}
	bindings, err := a.Store.ProductBindings()
	return stopped(now, credential != "", bindings), false, err
}

// stopped is what is known while Outpost doesn't run.
func stopped(now settings.Settings, account bool, bindings []settings.ProductBinding) control.State {
	s := control.State{Legacy: account, Settings: now}
	for _, p := range bindings {
		one := control.ProductAccess{ID: p.Product.ID, Name: p.Product.Name, Active: p.Credential != "", Disconnecting: p.Disconnecting, Allowed: p.Approved}
		if p.Credential == "" {
			one.Link.State = link.LoggedOut
		}
		if has := now.Product(p.Product.ID); has != nil {
			one.Folder = settings.Show(has.Folder)
		}
		s.Connections = append(s.Connections, one)
	}
	return s
}

func linkedIn(s control.State) (all []linked) {
	for i, p := range s.Connections {
		all = append(all, linked{p.ID, p.Name, p.Folder, &s.Connections[i]})
	}
	if s.Legacy {
		for _, p := range s.Settings.Products {
			if !slices.ContainsFunc(all, func(one linked) bool { return one.id == p.ID }) {
				folder, _ := s.Settings.FolderOf(p.ID)
				all = append(all, linked{id: p.ID, name: p.Name, folder: settings.Show(folder)})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b linked) int { return cmp.Or(view.ByName(a.name, b.name), cmp.Compare(a.id, b.id)) })
	return all
}

const howToConnect = "For a pairing code, open Outposts in the settings of a product in CloudReady. Then run: outpost products --connect CODE"

// find gives the product with a name or an id, or without one the only one that there is.
func find(all []linked, name string) (linked, error) {
	var found []linked
	var names, ids []string
	for _, p := range all {
		names = append(names, p.name)
		if name == p.id || name == "" && len(all) == 1 || strings.EqualFold(name, p.name) {
			found, ids = append(found, p), append(ids, fmt.Sprintf("%s in %s", p.id, p.folder))
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(all) == 0:
		return linked{}, fmt.Errorf("this computer isn't connected to a product yet. %s", howToConnect)
	case len(found) > 1:
		return linked{}, fmt.Errorf("there are %d products with the name %s. Take one by its id: %s", len(found), name, strings.Join(ids, ", "))
	case name == "":
		return linked{}, fmt.Errorf("say for which product, with --product. There are: %s", strings.Join(names, ", "))
	}
	return linked{}, fmt.Errorf("this computer isn't connected to a product %q. There are: %s", name, strings.Join(names, ", "))
}

var harmless = regexp.MustCompile(`^[\pL\pN][\pL\pN ._-]*$`)

// typed is a product in a command that the person copies. Its name was written in CloudReady, so one that a shell would read in another way isn't put there.
func typed(p linked, all []linked) string {
	same := 0
	for _, one := range all {
		if strings.EqualFold(one.name, p.name) {
			same++
		}
	}
	switch {
	case same > 1 || !harmless.MatchString(p.name):
		return p.id
	case strings.Contains(p.name, " "):
		return `"` + p.name + `"`
	}
	return p.name
}

func (a App) listProducts() error {
	s, running, err := a.connections()
	if err != nil {
		return err
	}
	all := linkedIn(s)
	if len(all) == 0 {
		fmt.Fprintf(a.Out, "No product is connected to this computer. %s\n", howToConnect)
		return nil
	}
	if !running {
		fmt.Fprintf(a.Out, "%s\n\n", errStopped)
	}
	wide := 0
	for _, p := range all {
		wide = max(wide, len([]rune(p.name)))
	}
	for _, p := range all {
		fmt.Fprintf(a.Out, "%-*s  %s\n", wide, p.name, p.about(s, all))
	}
	return nil
}

// about is the connection, the folder, and whether its people can run agents here. A command comes last, so that it can be copied.
func (p linked) about(s control.State, all []linked) string {
	folder := ""
	if p.folder != "" {
		folder = ". " + p.folder
	}
	if p.access == nil {
		said := connectionState(s.Link) + " over your account" + folder
		if s.Link.State == "" { // Outpost doesn't run
			said = "Over your account" + folder
		}
		for _, u := range s.Upgrades {
			if u.ID == p.id && u.Ready {
				said += ". It can have a key of its own: outpost products --upgrade " + typed(p, all)
			} else if u.ID == p.id {
				said += ". It can’t have a key of its own yet: " + strings.TrimSuffix(u.Why, ".")
			}
		}
		return said
	}
	if p.access.Link.State == link.LoggedOut && !p.access.Disconnecting && !p.access.Upgrading && p.access.Wrong == "" {
		return "Not connected any more" + folder + ". Connect it again with: outpost products --connect CODE"
	}
	said := stateOf(*p.access) + folder
	switch {
	case !p.access.Active || p.access.Disconnecting || p.access.Wrong != "":
		return said
	case p.access.Allowed:
		return said + ". Allowed on this computer"
	case p.access.CanAllow:
		return said + ". " + waiting(p, all)
	case p.access.Link.State == "": // nothing runs that knows more
		return said + ". Not allowed on this computer yet"
	}
	return said + ". Not allowed on this computer yet: " + unallowed(p)
}

// stateOf is how the connection of a product is.
func stateOf(p control.ProductAccess) string {
	state := connectionState(p.Link)
	switch {
	case p.Disconnecting:
		state = "Disconnecting; waiting for CloudReady"
	case p.Upgrading:
		state = "Upgrade pending"
	case !p.Active && p.Link.State == link.Connected:
		state = "Not connected"
	}
	if p.Wrong != "" {
		state += ": " + strings.TrimSuffix(p.Wrong, ".")
	}
	return state
}

func waiting(p linked, all []linked) string {
	return "Waiting for you: outpost products --allow " + typed(p, all)
}

// unallowed says why people of a product can't be allowed now, or nothing when they can.
func unallowed(p linked) string {
	switch is := p.access; {
	case is.CanAllow:
		return ""
	case is.Disconnecting:
		return "it is being disconnected"
	case is.Wrong != "":
		return is.Wrong
	case is.Link.State != link.Connected:
		return "Outpost isn’t connected to CloudReady for it now"
	case noSandbox():
		return "there is no sandbox on this system"
	case is.Sandbox != "Sandbox on":
		return "the sandbox is off. Turn it on with: outpost permissions --sandbox on"
	case is.Folder == "":
		return "it has no folder of its own. Choose one with: outpost folders"
	}
	return "nobody can use it yet. Choose who in CloudReady, in the permissions of this Outpost"
}

// told sends a request that says by itself what was wrong.
func (a App) told(do, about string, yes bool) (control.State, error) {
	said, err := local.Ask(a.Store.Socket(), do, about, yes)
	if errors.Is(err, local.ErrNotRunning) {
		err = errStopped
	} else if err == nil && said.Failed != "" {
		err = errors.New(said.Failed)
	}
	return said.State, err
}

// until looks at the Outpost that runs until `is` says that it has seen enough, or for so long. Then it gives what was there last.
func (a App) until(ctx context.Context, long time.Duration, is func(control.State) bool) (control.State, error) {
	for end := time.Now().Add(long); ; {
		s, err := a.told(local.Look, "", false)
		if err != nil || is(s) || time.Now().After(end) {
			return s, err
		}
		select {
		case <-ctx.Done():
			return s, errors.New("stopped before it was done. See: outpost products")
		case <-time.After(time.Second / 10):
		}
	}
}

// reviewed waits until Outpost has done what it was asked about a connection, and gives how that is now.
func (a App) reviewed(ctx context.Context, id string) (control.State, error) {
	s, err := a.until(ctx, settling, func(s control.State) bool { return s.Pairing.ID != id || !s.Pairing.Busy })
	switch {
	case err != nil:
		return s, err
	case s.Pairing.ID != id:
		return s, errors.New("another connection was begun in the meantime, so this one was cancelled")
	case s.Pairing.Busy:
		return s, errors.New("CloudReady takes too long to answer. See later how it went with: outpost products")
	case s.Pairing.Wrong != "":
		return s, errors.New(s.Pairing.Wrong)
	}
	return s, nil
}

// finish does what was reviewed, after the person said yes to it.
func (a App) finish(ctx context.Context, id string, q ask.Question, no string) error {
	yes, err := a.decide(ctx, q)
	if err != nil {
		return err
	}
	if !yes {
		return errors.New(no)
	}
	if _, err := a.told(local.PairConnect, id, false); err != nil {
		return err
	}
	s, err := a.reviewed(ctx, id)
	if err == nil && s.Pairing.Product != "" { // it is still there, so nothing was done
		err = errors.New("Outpost couldn't do that now. Try again in a moment")
	}
	return err
}

// dropped ends a review that isn't needed any more, so that it waits nowhere, such as in the window.
func (a App) dropped(id string) { local.Ask(a.Store.Socket(), local.PairCancel, id, false) }

// connectProduct also sets up a computer that has nothing of Outpost yet but the program, because it can have no screen for the window.
func (a App) connectProduct(ctx context.Context, code, folder string) error {
	if err := a.reach(ctx, func() error { _, err := local.Ask(a.Store.Socket(), local.Look, "", false); return err }); err != nil {
		return err
	}
	said, err := local.LookAtCode(a.Store.Socket(), code, "")
	if err != nil {
		return err
	}
	if said.Failed != "" {
		return errors.New(said.Failed) // what is under review then, if anything, is of the window
	}
	id := said.State.Pairing.ID
	defer a.dropped(id)
	s, err := a.reviewed(ctx, id)
	if err != nil {
		return err
	}
	name, product, undo, where := s.Pairing.Product, s.Pairing.ProductID, func() {}, "%s"
	if folder = strings.TrimSpace(folder); folder != "" {
		folder = settings.Typed(a.Folder, folder)
		if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) { // the question says so, because it can be a typing mistake
			where = "the new folder %s"
		}
	} else {
		var place control.Place
		place, undo, err = a.asksFolder(ctx, s.Settings, product, name, true)
		if errors.Is(err, errNoTerminal) {
			return fmt.Errorf("%w, or say where the projects of %s are with --folder", err, name)
		}
		if err != nil {
			return err
		}
		if folder = place.Path; folder == "" {
			return fmt.Errorf("no folder was chosen, so this computer isn't connected to %s", name)
		}
	}
	if _, err = local.AskToMove(a.Store.Socket(), local.PairFolder, id, folder, nil); err == nil {
		s, err = a.reviewed(ctx, id)
	}
	if err == nil {
		err = a.finish(ctx, id, ask.Question{Title: fmt.Sprintf("Connect to %s?", name), Yes: "Connect", No: "Cancel",
			Text: fmt.Sprintf("Its agents work in "+where+". No other product can be in it. A key of its own stays on this computer.", s.Pairing.Folder)},
			"cancelled. This computer isn't connected to "+name)
	}
	if err != nil {
		undo()
		return err
	}
	return a.sayConnected(ctx, product, name+" is connected.")
}

// sayConnected says what came of a new connection or key, and what the person has to do before an agent starts.
func (a App) sayConnected(ctx context.Context, id, done string) error {
	var all []linked
	var p linked
	var since time.Time // who can use it comes right after the connection is there
	s, err := a.until(ctx, 15*time.Second, func(s control.State) bool {
		all = linkedIn(s)
		i := slices.IndexFunc(all, func(one linked) bool { return one.id == id && one.access != nil })
		if i < 0 {
			return false
		}
		p = all[i]
		if p.access.Link.State != link.Connected {
			return false
		}
		if since.IsZero() {
			since = time.Now()
		}
		return p.access.Allowed || p.access.CanAllow || p.access.Wrong != "" || time.Since(since) > 3*time.Second
	})
	if err != nil {
		return err
	}
	switch {
	case p.access == nil || p.access.Link.State != link.Connected:
		done += " Outpost is still reaching CloudReady for it. See: outpost products"
	case p.access.Allowed:
		done += " Its people can run agents on this computer."
	case p.access.CanAllow:
		done += " No agent of it starts until you allow it: outpost products --allow " + typed(p, all)
	default:
		done += fmt.Sprintf(" No agent of it starts yet: %s.\nThen allow it here: outpost products --allow %s", strings.TrimSuffix(unallowed(p), "."), typed(p, all))
	}
	fmt.Fprintln(a.Out, done)
	if settings.KindOf(s.Have, "") == nil {
		fmt.Fprintln(a.Out, "No agent is enabled yet. See which there are with: outpost agents")
	}
	return nil
}

func (a App) replaceKey(ctx context.Context, p linked, code string) error {
	if p.access == nil {
		return fmt.Errorf("%s is connected over your account, and has no key of its own yet. Give it one with --upgrade", p.name)
	}
	said, err := local.LookAtCode(a.Store.Socket(), code, p.id)
	if err != nil {
		return err
	}
	if said.Failed != "" {
		return errors.New(said.Failed) // what is under review then, if anything, is of the window
	}
	id := said.State.Pairing.ID
	defer a.dropped(id)
	if _, err := a.reviewed(ctx, id); err != nil {
		return err
	}
	if err := a.finish(ctx, id, ask.Question{Title: fmt.Sprintf("Replace the key for %s?", p.name), Yes: "Replace key", No: "Cancel",
		Text: "Outpost connects with the new key, and the old one ends. Its agents go on, and its folder stays."},
		"cancelled. The key wasn't replaced"); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "The key for %s is replaced.\n", p.name)
	return nil
}

func (a App) upgradeProduct(ctx context.Context, p linked) error {
	if p.access != nil && p.access.Active {
		return fmt.Errorf("%s has a key of its own already", p.name)
	}
	if _, err := a.told(local.Upgrades, "", false); err != nil {
		return err
	}
	offered := func(s control.State) *control.ProductUpgrade {
		if i := slices.IndexFunc(s.Upgrades, func(u control.ProductUpgrade) bool { return u.ID == p.id }); i >= 0 {
			return &s.Upgrades[i]
		}
		return nil
	}
	s, err := a.until(ctx, 15*time.Second, func(s control.State) bool { return offered(s) != nil })
	if err != nil {
		return err
	}
	if is := offered(s); is == nil {
		return fmt.Errorf("CloudReady doesn't offer a key of its own for %s now", p.name)
	} else if !is.Ready {
		return fmt.Errorf("%s can't have a key of its own yet: %s", p.name, strings.TrimSuffix(is.Why, "."))
	}
	if s, err = a.told(local.Upgrade, p.id, false); err != nil {
		return err
	}
	id := s.Pairing.ID
	defer a.dropped(id)
	if err := a.finish(ctx, id, ask.Question{Title: fmt.Sprintf("Use a product key for %s?", p.name), Yes: "Use product key", No: "Cancel",
		Text: fmt.Sprintf("This product uses its current folder %s and the sandbox. Local permissions stay on this computer.", p.folder)},
		fmt.Sprintf("cancelled. %s stays connected over your account", p.name)); err != nil {
		return err
	}
	// CloudReady switches once the new connection is there
	var now *control.ProductAccess
	if _, err := a.until(ctx, 30*time.Second, func(s control.State) bool {
		i := slices.IndexFunc(s.Connections, func(one control.ProductAccess) bool { return one.ID == p.id })
		if i >= 0 {
			now = &s.Connections[i]
		}
		return i >= 0 && !now.Upgrading
	}); err != nil {
		return err
	}
	switch {
	case now == nil || now.Upgrading:
		fmt.Fprintf(a.Out, "CloudReady is switching %s to its own key. See: outpost products\n", p.name)
		return nil
	case !now.Active:
		return fmt.Errorf("%s stays connected over your account: %s", p.name, cmp.Or(now.Wrong, "CloudReady didn't take the new key"))
	}
	return a.sayConnected(ctx, p.id, p.name+" has a key of its own now.")
}

func (a App) allowProduct(ctx context.Context, p linked, all []linked) error {
	switch {
	case p.access == nil:
		return fmt.Errorf("%s is connected over your account. Who can use it is answered with: outpost connect", p.name)
	case p.access.Allowed:
		fmt.Fprintf(a.Out, "%s is allowed on this computer already.\n", p.name)
		return nil
	case !p.access.CanAllow:
		return fmt.Errorf("%s can't be allowed now: %s", p.name, strings.TrimSuffix(unallowed(p), "."))
	}
	who := p.access.Grant
	if p.access.Grant == "Named product members" {
		var names []string
		for _, one := range p.access.Users {
			names = append(names, one.Name)
		}
		if len(names) > 0 {
			who += " (" + strings.Join(names, ", ") + ")"
		}
	}
	yes, err := a.decide(ctx, ask.Question{Title: fmt.Sprintf("Allow product use for %s?", p.name), Yes: "Allow", No: "Cancel",
		Text: fmt.Sprintf("%s can run agents here then, you too. They use your logins for the agents and Git, and can open all of %s.", who, p.folder)})
	if err != nil {
		return err
	}
	if !yes {
		return fmt.Errorf("cancelled. No agent of %s starts here", p.name)
	}
	if _, err := a.told(local.Allow, p.id, true); err != nil {
		return err
	}
	a.journal().Write("%s was allowed on this computer, with a command", p.name)
	fmt.Fprintf(a.Out, "%s is allowed on this computer. To take that back: outpost products --revoke %s\n", p.name, typed(p, all))
	return nil
}

// revokeProduct asks nothing, because it only takes away.
func (a App) revokeProduct(p linked, all []linked) error {
	if p.access == nil {
		return fmt.Errorf("%s is connected over your account. Choose in CloudReady who can use it, or end it with: outpost products --disconnect %s", p.name, typed(p, all))
	}
	if !p.access.Allowed {
		fmt.Fprintf(a.Out, "%s isn't allowed on this computer, so no agent of it runs.\n", p.name)
		return nil
	}
	if _, err := a.told(local.Allow, p.id, false); err != nil {
		return err
	}
	a.journal().Write("%s isn't allowed on this computer any more, with a command", p.name)
	fmt.Fprintf(a.Out, "%s isn't allowed on this computer any more, and its agents stop. To allow it again: outpost products --allow %s\n", p.name, typed(p, all))
	return nil
}

func (a App) disconnectProduct(ctx context.Context, p linked) error {
	if p.access != nil && p.access.Disconnecting {
		fmt.Fprintf(a.Out, "%s is being disconnected already. Outpost will finish that when it can reach CloudReady.\n", p.name)
		return nil
	}
	if p.access != nil && !p.access.Active && !p.access.Upgrading {
		fmt.Fprintf(a.Out, "%s isn't connected any more.\n", p.name)
		return nil
	}
	text := "Its agents will stop. Your files stay in this folder: " + p.folder + "."
	if p.folder == "" {
		text = "Its agents will stop. Your files stay."
	}
	yes, err := a.decide(ctx, ask.Question{Title: fmt.Sprintf("Disconnect %s?", p.name), Text: text, Yes: "Disconnect", No: "Cancel"})
	if err != nil {
		return err
	}
	if !yes {
		return fmt.Errorf("cancelled. This computer is still connected to %s", p.name)
	}
	bound, err := a.connected()
	if err != nil {
		return err
	}
	bound = slices.DeleteFunc(bound, func(one settings.ProductBinding) bool { return one.Product.ID != p.id })
	late := false
	if len(bound) > 0 {
		untold, still, why := a.disconnect(ctx, bound)
		if len(still) > 0 {
			return fmt.Errorf("this computer is still connected to %s: %w", p.name, why)
		}
		late = len(untold) > 0
	} else if _, err := a.told(local.Leave, p.id, false); err != nil {
		return err
	}
	a.journal().Write("Disconnected from %s, with a command", p.name)
	fmt.Fprintf(a.Out, "%s is disconnected from this computer. Your files stay.\n", p.name)
	if late {
		fmt.Fprintf(a.Out, "CloudReady couldn't be told yet. Outpost tries again while it runs, or do it yourself: %s\n", byHand(p.name))
	}
	return nil
}

// reach asks the Outpost that runs, and starts it when none does, also on a computer that it was never set up on.
func (a App) reach(ctx context.Context, asked func() error) error {
	started := false
	for end := time.Now().Add(20 * time.Second); ; {
		err := asked()
		if !errors.Is(err, local.ErrNotRunning) {
			return err
		}
		if time.Now().After(end) {
			return fmt.Errorf("Outpost didn’t start. The log may say why: %s", settings.Show(a.Store.Log()))
		}
		if !started && !a.running() {
			if _, err := a.Store.Load(); errors.Is(err, settings.ErrNone) {
				if _, err := a.Store.Change(func(*settings.Settings) error { return nil }); err != nil {
					return err
				}
			}
			if err := a.Service.Install(a.Program); errors.Is(err, background.ErrOnlyNow) {
				fmt.Fprintf(a.Out, "Outpost was started, but %v.\nAfter a restart, run: outpost start\n", err)
			} else if err != nil {
				return fmt.Errorf("Outpost couldn’t be started: %w", err)
			}
			started = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second / 10):
		}
	}
}
