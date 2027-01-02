package window

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Do is what someone pressed. These are all the things that the window can ask for.
type Do string

const (
	OpenSite          Do = "open-site"     // CloudReady, in the browser of the person
	OpenSettings      Do = "open-settings" // the window of the settings. The small one closes
	OpenChat          Do = "open-chat"     // ID is the agent
	OpenPage          Do = "open-page"     // ID is the agent
	Stop              Do = "stop"          // ID is the agent
	StopAll           Do = "stop-all"      //
	Restarts          Do = "restart"       // the agents of Settings.Restart
	Seen              Do = "seen"          // ID is an agent that is Lost
	Migrate           Do = "migrate"       // ID is the terminal
	TryAgain          Do = "try-again"     // connect now
	LogIn             Do = "log-in"        //
	Quit              Do = "quit"          //
	Answer            Do = "answer"        // ID is the question, Value the answer, and Items what was chosen in it
	ChooseFolder      Do = "choose-folder" // opens the question of the system for a folder. ID is the product, or the question with a Pick
	UndoMove          Do = "undo-move"     // ID is one of the moves
	FinishMove        Do = "finish-move"   // for projects that are only partly moved
	Set               Do = "set"           // ID is the setting, and Value what it is from now on
	SetFor            Do = "set-for"       // the same for the agents of the person Who
	AsOthers          Do = "as-others"     // the person Who has nothing of their own any more
	Limit             Do = "limit"         // Value is the number
	SetMemory         Do = "memory"        // Value is "automatic", "off", or a number of GB
	Rename            Do = "rename"        // opens where the site has the name and the starting prompt of this computer
	AskProducts       Do = "ask-products"  // brings the questions of Joining back
	AddSite           Do = "add-site"      // ID is one of the refused websites
	UpdateIt          Do = "update"        // the newer version of Settings.Update. The person is asked first
	CheckNow          Do = "check-now"     // looks for a newer version than that of Settings.Update
	AgentList         Do = "agent-list"
	RefreshAgents     Do = "refresh-agents" // explicitly rescan installed agents
	LookAgain         Do = "look-again"     // looks now which agents are installed and ready, because somebody opened their page
	MakeDefault       Do = "make-default"   // ID is the enabled agent to make the default
	TurnOn            Do = "turn-on"        // ID is one of the agents that are off, or that were found. It is tested first
	TurnOff           Do = "turn-off"       // ID is one of the agents that are on
	TestAgent         Do = "test-agent"     // the same, and also one that can't start
	RemoveAgent       Do = "remove-agent"   // ID is one of the agents that Outpost has no code for
	AddAgent          Do = "add-agent"      // Typed is what the person typed. It is tested first
	PairLook          Do = "pair-look"
	PairChoose        Do = "pair-choose"
	PairConnect       Do = "pair-connect"
	PairCancel        Do = "pair-cancel"
	AllowProduct      Do = "allow-product"
	Operator          Do = "operator"
	RotateLook        Do = "rotate-look"
	DisconnectProduct Do = "disconnect-product"
	UpgradeList       Do = "upgrade-list"
	UpgradeReview     Do = "upgrade-review"
)

// Action is one press. It names something that the State has, and the program looks up what that is. Only AddAgent has a command and a path in it, which the person typed.
type Action struct {
	Do    Do       `json:"do"`
	ID    string   `json:"id,omitempty"`
	Value string   `json:"value,omitempty"`
	Items []string `json:"items,omitempty"`
	Who   string   `json:"who,omitempty"`
	Typed *Typed   `json:"typed,omitempty"`
}

// has says which fields an action has, as "id", "value", "items", "who" and "typed". Only Items can be left out.
var has = map[Do]string{
	OpenSite: "", OpenSettings: "", OpenChat: "id", OpenPage: "id", Stop: "id", StopAll: "", Restarts: "", Seen: "id", Migrate: "id", TryAgain: "", LogIn: "", Quit: "",
	Answer: "id value items", ChooseFolder: "id", UndoMove: "id", FinishMove: "", Set: "id value", SetFor: "id value who", AsOthers: "who", Limit: "value", SetMemory: "value", Rename: "", AskProducts: "", AddSite: "id",
	UpdateIt: "", CheckNow: "",
	LookAgain: "", AgentList: "", RefreshAgents: "", MakeDefault: "id", TurnOn: "id", TurnOff: "id", TestAgent: "id", RemoveAgent: "id", AddAgent: "typed",
	PairLook: "value", PairChoose: "id", PairConnect: "id", PairCancel: "", AllowProduct: "id value", Operator: "id value", RotateLook: "id value", DisconnectProduct: "id", UpgradeList: "", UpgradeReview: "id",
}

func (a Action) check() error {
	fields, known := has[a.Do]
	if !known {
		return fmt.Errorf("the window can't ask for %q", a.Do)
	}
	for _, f := range []struct {
		name string
		is   bool
	}{{"id", a.ID != ""}, {"value", a.Value != ""}, {"who", a.Who != ""}, {"typed", a.Typed != nil}} {
		if f.is != strings.Contains(fields, f.name) {
			return fmt.Errorf("the %s of %q is wrong", f.name, a.Do)
		}
	}
	if len(a.Items) > 0 && !strings.Contains(fields, "items") {
		return fmt.Errorf("%q has no items", a.Do)
	}
	return nil
}

// mostTyped is how many bytes each of what is typed can have. It is far more than the box takes.
const mostTyped = 20_000

var errGone = errors.New("it isn't in the window any more")

// Allows says whether an action is about something that this State has, and that can be pressed in it. The program asks before it does anything, so the
// window can't do more than what it shows.
func (s State) Allows(a Action) error {
	if err := a.check(); err != nil {
		return err
	}
	if s.Ending {
		return errGone
	}
	ok := false
	switch a.Do {
	case OpenSite, OpenSettings, Quit:
		ok = true
	case OpenChat, OpenPage, Stop:
		one := s.agent(a.ID)
		ok = one != nil && (a.Do != OpenChat || one.Chat) && (a.Do != OpenPage || one.Page) && (a.Do != Stop || !one.Lost)
	case Seen:
		one := s.agent(a.ID)
		ok = one != nil && one.Lost
	case Restarts:
		ok = s.Settings.Restart != nil && !s.Settings.Locked
	case AskProducts:
		ok = len(s.Joining) > 0
	case StopAll, Rename:
		ok = !s.Settings.Off
	case PairLook:
		ok = s.Settings.CanPair && !s.Settings.Pairing.Busy && s.Settings.Pairing.Product == "" && len(a.Value) <= 128
	case PairChoose, PairConnect:
		p := s.Settings.Pairing
		ok = s.Settings.CanPair && !p.Busy && p.ID == a.ID && p.Product != "" &&
			(a.Do == PairChoose && !p.Rotation && !p.Upgrade && s.Settings.CanPickPairing || a.Do == PairConnect && (p.Folder != "" || p.Rotation))
	case PairCancel:
		ok = !s.Settings.Pairing.Busy
	case UpgradeList:
		ok = s.Settings.Legacy
	case UpgradeReview:
		ok = s.Settings.Legacy && s.Settings.CanPair && !s.Settings.Pairing.Busy &&
			slices.ContainsFunc(s.Settings.Upgrades, func(one ProductUpgrade) bool { return one.ID == a.ID && one.Ready })
	case DisconnectProduct:
		if s.Settings.Locked || slices.ContainsFunc(s.Settings.Folders, func(f Folder) bool {
			return f.ID == a.ID && f.Disconnecting
		}) {
			break
		}
		scoped := slices.IndexFunc(s.Settings.Connections, func(p ProductAccess) bool { return p.ID == a.ID })
		if scoped >= 0 {
			p := s.Settings.Connections[scoped]
			ok = (p.Active || p.Upgrading) && !p.Disconnecting
		} else {
			ok = s.Settings.Legacy && a.ID != "all" && in(s.Settings.Folders, a.ID)
		}
	case RotateLook:
		ok = !s.Settings.Locked && s.Settings.CanPair && !s.Settings.Pairing.Busy && s.Settings.Pairing.Product == "" &&
			len(a.Value) <= 128 && slices.ContainsFunc(s.Settings.Connections, func(p ProductAccess) bool {
			return p.ID == a.ID && p.Active && !p.Disconnecting
		})
	case AllowProduct, Operator:
		for _, p := range s.Settings.Connections {
			if s.Settings.Locked || !p.Active || p.ID != a.ID {
				continue
			}
			if a.Do == AllowProduct {
				ok = a.Value == "yes" && p.CanAllow || a.Value == "no" && p.Allowed
			} else {
				ok = a.Value == "none" && p.Operator != "" || p.CanAllow && p.Allowed &&
					slices.ContainsFunc(p.Users, func(user ProductUser) bool { return user.ID == a.Value })
			}
			break
		}
	case Migrate:
		ok = slices.ContainsFunc(s.Terminals, func(t Terminal) bool { return t.ID == a.ID })
	case TryAgain, LogIn, FinishMove:
		ok = s.Trouble != nil && s.Trouble.Button != nil && s.Trouble.Button.Do == a.Do
	case Answer:
		q := s.question(a.ID)
		ok = q != nil && q.takes(a)
	case ChooseFolder:
		for _, q := range []*Question{s.Question, s.Settings.Question} {
			ok = ok || q != nil && (q.ID == a.ID && q.Pick != nil || in(q.Folders, a.ID))
		}
		ok = ok || in(s.Settings.Folders, a.ID) && !s.Settings.Locked
	case UndoMove:
		ok = slices.ContainsFunc(s.Settings.Moves, func(m Moved) bool { return m.ID == a.ID }) && !s.Settings.Locked
	case Set:
		for _, g := range s.Settings.Groups {
			ok = ok || takes(g.Settings, a) && !s.Settings.Locked
		}
		if b := s.Settings.Browser; !s.Settings.Locked {
			ok = ok || takes([]Setting{b.Use}, a) || takes([]Setting{b.Preferred}, a) && b.can(a.Value) || a.ID == OtherBrowser && b.can("other")
		}
		if u := s.Settings.Update; u != nil && u.Itself != nil {
			ok = ok || takes([]Setting{*u.Itself}, a) && !s.Settings.Locked
		}
	case UpdateIt:
		ok = s.Settings.Update != nil && s.Settings.Update.Offered
	case CheckNow:
		ok = s.Settings.Update != nil && s.Settings.Update.Checks && !s.Settings.Update.Checking
	case SetFor:
		ok = s.user(a.Who) != nil && takes(s.Settings.Own, a) && !s.Settings.Locked
	case AsOthers:
		one := s.user(a.Who)
		ok = one != nil && one.Own && !s.Settings.Locked
	case Limit:
		n, err := strconv.Atoi(a.Value)
		ok = err == nil && n >= 1 && n <= s.Settings.MostAgents && !s.Settings.Locked
	case SetMemory:
		n, err := strconv.Atoi(a.Value)
		m := s.Settings.Memory
		ok = m != nil && !s.Settings.Locked && (a.Value == "automatic" || a.Value == "off" || err == nil && n >= 1 && n <= m.Most)
	case AddSite:
		ok = slices.Contains(s.Settings.Refused, a.ID) && !s.Settings.Locked
	case LookAgain, AgentList:
		ok = true
	case RefreshAgents:
		ok = !s.Settings.Agents.Refreshing
	case MakeDefault:
		one := kind(s.Settings.Agents.On, a.ID)
		ok = one != nil && !one.First && !s.Settings.Locked
	case TurnOn:
		one := kind(s.Settings.Agents.Off, a.ID)
		ok = one != nil && !one.Needs && s.Settings.Agents.Changes
	case TurnOff:
		ok = kind(s.Settings.Agents.On, a.ID) != nil && !s.Settings.Locked
	case TestAgent:
		one := kind(s.Settings.Agents.On, a.ID)
		ok = one != nil && one.Added && s.Settings.Agents.Changes
	case RemoveAgent:
		for _, all := range [][]Kind{s.Settings.Agents.On, s.Settings.Agents.Off} {
			one := kind(all, a.ID)
			ok = ok || one != nil && one.Added && !s.Settings.Locked
		}
	case AddAgent:
		ok = s.Settings.Agents.Adds && s.Settings.Agents.Changes && len(a.Typed.Command) <= mostTyped && len(a.Typed.Name) <= mostTyped && len(a.Typed.Login) <= mostTyped
	}
	if !ok {
		return errGone
	}
	return nil
}

// can says whether this browser can be chosen now.
func (b Browser) can(value string) bool {
	return slices.ContainsFunc(b.About, func(one About) bool { return one.Value == value && !one.Cant })
}

func in(folders []Folder, id string) bool {
	return slices.ContainsFunc(folders, func(f Folder) bool { return f.ID == id })
}

// takes says whether one of these settings can get that value.
func takes(all []Setting, a Action) bool {
	return slices.ContainsFunc(all, func(one Setting) bool {
		return one.ID == a.ID && !one.Gray && slices.ContainsFunc(one.Values, func(v Value) bool { return v.Value == a.Value })
	})
}

func kind(all []Kind, id string) *Kind {
	if i := slices.IndexFunc(all, func(k Kind) bool { return k.ID == id }); i >= 0 {
		return &all[i]
	}
	return nil
}

func (s State) user(id string) *User {
	for _, u := range s.Settings.Users {
		if i := slices.IndexFunc(u.All, func(one User) bool { return one.ID == id }); i >= 0 {
			return &u.All[i]
		}
	}
	return nil
}

func (s State) agent(id string) *Agent {
	all := s.Needs
	for _, p := range s.Products {
		all = append(all[:len(all):len(all)], p.Agents...)
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i]
		}
	}
	return nil
}

func (s State) question(id string) *Question {
	for _, q := range []*Question{s.Question, s.Settings.Question, s.Settings.Agents.Test} {
		if q != nil && q.ID == id {
			return q
		}
	}
	for i := range s.Asks {
		if s.Asks[i].ID == id {
			return &s.Asks[i]
		}
	}
	return nil
}

// takes says whether this can be an answer: one that is offered, with items that are there, each once.
func (q Question) takes(a Action) bool {
	seen := map[string]bool{}
	for _, id := range a.Items {
		if seen[id] || !slices.ContainsFunc(q.Items, func(i Item) bool { return i.ID == id }) {
			return false
		}
		seen[id] = true
	}
	return slices.ContainsFunc(q.Answers, func(c Choice) bool { return c.Value == a.Value && (!c.Counts || len(a.Items) > 0) })
}
