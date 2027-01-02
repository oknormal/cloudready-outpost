package view

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// Do is what someone pressed. These are all the things that can be done in Outpost itself.
type Do string

const (
	OpenSite      Do = "open-site"      // CloudReady, in the browser of the person. With the ID of a product, it is the page of that with its Outposts
	OpenAsks      Do = "open-asks"      // ID is a question. Opens where CloudReady shows it, for one that is too long for here
	OpenChat      Do = "open-chat"      // ID is the agent
	OpenPage      Do = "open-page"      // ID is the agent
	Stop          Do = "stop"           // ID is the agent
	StopAll       Do = "stop-all"       //
	Restarts      Do = "restart"        // agents that have earlier settings start again with those of now
	Seen          Do = "seen"           // ID is an agent that didn't come back. It isn't shown any more
	Answer        Do = "answer"         // ID is the question, and Value is Yes or No
	Migrate       Do = "migrate"        // ID is the terminal
	TryAgain      Do = "try-again"      // connects now
	LogIn         Do = "log-in"         //
	LogOut        Do = "log-out"        //
	Quit          Do = "quit"           //
	ChooseFolder  Do = "choose-folder"  // ID is the product. Asks for its folder on the desktop
	AskProducts   Do = "ask-products"   // brings the questions about products back to the desktop
	UndoMove      Do = "undo-move"      // ID is one of the moves. Asks first
	FinishMove    Do = "finish-move"    // for projects that are only partly moved
	Set           Do = "set"            // ID is the setting, and Value what it is from now on
	SetFor        Do = "set-for"        // the same for the agents of the person Who
	AsOthers      Do = "as-others"      // takes away what was chosen for the person Who
	Limit         Do = "limit"          // Value is the number
	Memory        Do = "memory"         // Value is as in settings.SetMemoryLimit
	AddSite       Do = "add-site"       // ID is one of the refused websites
	Rename        Do = "rename"         // opens where CloudReady has the name of this computer, and its starting prompt
	UpdateIt      Do = "update"         // asks whether to install the newer version now
	CheckNow      Do = "check-now"      // looks for a newer version, and installs nothing
	KeepFolders   Do = "keep-folders"   // products go on sharing a folder, and nobody is asked about that again
	RefreshAgents Do = "refresh-agents" // explicitly rescan installed agents
	LookAgain     Do = "look-again"     // looks now which agents are installed and ready
	MakeDefault   Do = "make-default"   // ID is the enabled agent to make the default
	TurnOn        Do = "turn-on"        // ID is such an agent, also one that was only found. It is tested first
	TurnOff       Do = "turn-off"       // ID is such an agent
	TestAgent     Do = "test-agent"     //
	RemoveAgent   Do = "remove-agent"   //
	AddAgent      Do = "add-agent"      // Typed is a new one. It is tested first
	OfTest        Do = "of-test"        // ID is the test as it was shown, and Value one of its answers
)

// The two answers to a Question.
const (
	Yes = "yes"
	No  = "no"
)

// Action is one press. It names what it is about by its id, so it always means what was shown, also when that has another place by now. Only AddAgent has a
// command and a path in it, which the person typed.
type Action struct {
	Do    Do
	ID    string
	Value string
	Who   string // is one of the Users, by their id
	Typed *window.Typed
}

// Hands do what is pressed.
type Hands struct {
	Control *control.Control
	// Browse shows an address in the browser of the person.
	Browse func(address string) error
	Quit   func()
	// Where it was pressed, for the log: "in the menu".
	Where string
}

var (
	errGone    = errors.New("it isn't there any more")
	errUnknown = errors.New("there is no such setting")
)

// Do does it. What can take a while goes on after that. An error is in the log already, and says that nothing was done.
func (h Hands) Do(a Action) error {
	err := h.do(a)
	if err != nil && a.Do != Set && a.Do != SetFor && a.Do != AsOthers && a.Do != Limit && a.Do != Memory && a.Do != AddSite && a.Do != KeepFolders && a.Do != AddAgent { // Control wrote those down
		h.Control.Log("%q was pressed %s, but %v", a.Do, h.Where, err)
	}
	return err
}

func (h Hands) do(a Action) error {
	c := h.Control
	there := func(ok bool) error {
		if !ok {
			return errGone
		}
		return nil
	}
	now := c.Look()
	agent := slices.IndexFunc(now.Agents, func(one control.Agent) bool { return one.Start == a.ID })
	switch a.Do {
	case OpenSite:
		if a.ID == "" {
			return h.Browse(now.Settings.Server + "/app")
		}
		for _, p := range now.Connections {
			if p.ID == a.ID && p.Active {
				return h.Browse(outposts(p.Server, p.ID))
			}
		}
		if !slices.ContainsFunc(now.Settings.Products, func(p settings.Product) bool { return p.ID == a.ID }) {
			return errGone
		}
		return h.Browse(outposts(now.Settings.Server, a.ID))
	case OpenAsks:
		for _, one := range now.Agents {
			for _, y := range one.Yours {
				if y.Request == a.ID {
					return h.Browse(outposts(now.Settings.Server, y.ProductID))
				}
			}
		}
		return errGone
	case OpenChat:
		chat := ""
		if agent >= 0 {
			chat = now.Agents[agent].Chat
		} else if i := slices.IndexFunc(now.Lost, func(l control.Lost) bool { return l.Start == a.ID }); i >= 0 {
			chat = now.Lost[i].Chat
		}
		if chat == "" {
			return errGone
		}
		return h.Browse(Address(now.Settings.Server, chat))
	case OpenPage:
		if agent < 0 {
			return errGone
		}
		c.OpenPage(a.ID)
	case Stop:
		if agent < 0 {
			return there(c.Seen(a.ID)) // the menu has only this for one that is Lost
		}
		c.StopAgent(a.ID)
	case StopAll:
		c.Log("Stopping all agents, %s", h.Where)
		c.StopAll()
	case Restarts:
		n, err := c.Restart(h.Where)
		if err != nil {
			return err
		}
		return there(n > 0)
	case Seen:
		return there(c.Seen(a.ID))
	case Answer:
		if a.Value != Yes && a.Value != No {
			return fmt.Errorf("%q isn't an answer", a.Value)
		}
		return there(c.Answer(a.ID, a.Value == Yes) || c.Decide(a.ID, a.Value == Yes))
	case Migrate:
		return there(c.Migrate(a.ID))
	case TryAgain:
		c.Reload()
	case LogIn:
		c.LogIn(h.Browse)
	case LogOut:
		c.LogOut(h.Browse)
	case Do(window.PairLook):
		c.BeginPairing(a.Value)
	case Do(window.UpgradeList):
		c.RefreshMigrations()
	case Do(window.UpgradeReview):
		c.BeginProductUpgrade(a.ID)
	case Do(window.RotateLook):
		c.BeginProductRotation(a.ID, a.Value)
	case Do(window.DisconnectProduct):
		return c.DisconnectProduct(a.ID)
	case Do(window.PairChoose):
		c.ChoosePairingFolder(a.ID)
	case Do(window.PairConnect):
		c.ConnectPairing(a.ID)
	case Do(window.PairCancel):
		c.CancelPairing()
	case Do(window.AllowProduct):
		c.SetProductAccess(a.ID, a.Value == Yes)
	case Do(window.Operator):
		operator := a.Value
		if operator == "none" {
			operator = ""
		}
		c.SetProductOperator(a.ID, operator)
	case Quit:
		h.Quit()
	case ChooseFolder:
		if !slices.ContainsFunc(settingsOf(now).Folders, func(f Folder) bool { return f.ID == a.ID }) {
			return errGone
		}
		c.ChooseFolder(a.ID)
	case AskProducts:
		c.AskProducts()
	case UndoMove:
		if !slices.ContainsFunc(now.Moves, func(m control.Moved) bool { return m.ID == a.ID }) {
			return errGone
		}
		c.AskUndoMove(a.ID)
	case FinishMove:
		c.AskUndoMove("")
	case Set:
		value := a.Value
		if a.ID == theOther {
			value = "changed" // the text doesn't go in the log
		}
		return c.Change("--"+a.ID+" "+value+", "+h.Where, func(s *settings.Settings) error {
			if a.ID == theOther || a.ID == settings.PreferredBrowser {
				return changeBrowser(s, now.Sandbox, a.ID, a.Value)
			}
			return change(s, a.ID, a.Value)
		})
	case SetFor, AsOthers:
		people := now.People()
		i := slices.IndexFunc(people, func(p protocol.Person) bool { return p.ID == a.Who })
		if i < 0 {
			return errGone
		}
		what := "--user " + a.Who + " --as-others, "
		if a.Do == SetFor {
			what = "--user " + a.Who + " --" + a.ID + " " + a.Value + ", "
		}
		return c.Change(what+h.Where, func(s *settings.Settings) error { return changeFor(s, people[i], a.ID, a.Value) })
	case Limit:
		limit, err := strconv.Atoi(a.Value)
		if err != nil {
			return err
		}
		return c.SetLimit(limit, h.Where)
	case Memory:
		return c.SetMemoryLimit(a.Value, h.Where)
	case Rename:
		if p := now.ProductAccess; p != nil && !now.Legacy {
			return h.Browse(outposts(p.Server, p.ID))
		}
		if len(now.Settings.Products) == 0 {
			return h.Browse(now.Settings.Server + "/app")
		}
		return h.Browse(outposts(now.Settings.Server, now.Settings.Products[0].ID))
	case KeepFolders:
		return c.Change("products go on sharing a folder, "+h.Where, func(s *settings.Settings) error { s.KeepFolders = true; return nil })
	case AddSite:
		return c.AddWebsite(a.ID)
	case UpdateIt:
		if u := updateOf(now); u == nil || !u.Offered {
			return errGone
		}
		c.AskUpdate()
	case CheckNow:
		if u := updateOf(now); u == nil || !u.Checks || u.Checking {
			return errGone
		}
		go c.CheckUpdate()
	case LookAgain:
		c.LookAgain()
	case Do(window.AgentList):
		return h.Browse("https://github.com/oknormal/cloudready-outpost/blob/main/internal/known/known.go#L64")
	case RefreshAgents:
		c.RefreshAgents()
	case MakeDefault:
		return c.ChangeKind(a.ID, settings.MakeFirst, h.Where)
	case TurnOn:
		return h.turnsOn(now, a.ID)
	case TurnOff:
		return c.ChangeKind(a.ID, settings.TurnOff, h.Where)
	case RemoveAgent:
		return c.ChangeKind(a.ID, settings.Remove, h.Where)
	case TestAgent:
		return c.TryAgain(a.ID, false, h.Where)
	case AddAgent:
		if a.Typed == nil {
			return errUnknown
		}
		return c.Added(a.Typed.Command, a.Typed.Name, a.Typed.Login, h.Where)
	case OfTest:
		return h.ofTest(now, a)
	default:
		return fmt.Errorf("Outpost can't do %q", a.Do)
	}
	return nil
}

// outposts is where CloudReady shows the Outposts of a product.
func outposts(server, product string) string {
	return server + "/app/" + product + "/settings/outposts"
}

// Address is where CloudReady shows a chat. See "Opening a chat" in PROTOCOL.md.
func Address(server, chat string) string { return server + "/app/chats/" + chat }
