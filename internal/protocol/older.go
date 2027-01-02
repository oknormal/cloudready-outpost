package protocol

import (
	"fmt"
	"slices"
)

// What is different on a connection with an older CloudReady. Before Catalogs there is no list of models, and before Preferences no policy. Before Naming, it only knows Claude Code, so each start is one of that. Before Browsing, nobody
// says what agents may use a browser for, so they get none. Before Telling, it hears nothing about what this computer has and how busy it is, and keeps no
// starting prompt: Outpost tells it the one of its own. Before Sharing, a computer has one folder for all products, and there are only agents of the person who runs it. The rest of Outpost
// only knows the messages of now, and these are what they are written as and read from.

// older is a message as such a connection has it.
type older interface {
	Message
	now() Message
}

// agent8 is one before Naming: all of them are Claude Code.
type agent8 struct {
	Start  string `json:"start"`
	State  State  `json:"state"`
	Reason Reason `json:"reason,omitzero"`
}

func (agent8) kind() string   { return Agent{}.kind() }
func (agent8) fromComputer()  {}
func (m agent8) check() error { return m.now().(Agent).check() }
func (m agent8) now() Message {
	return Agent{Start: m.Start, State: m.State, Reason: m.Reason, Agent: ClaudeCode}
}

func agents8(all []AgentState) []agent8 {
	old := []agent8{}
	for _, a := range all {
		switch a.Reason {
		case NoAgent:
			a.Reason = NotInstalled
		case Limit, CantKeep:
			a.Reason = Other
		}
		old = append(old, agent8{a.Start, a.State, a.Reason})
	}
	return old
}

func agentsNow(all []agent8) []AgentState {
	now := []AgentState{}
	for _, a := range all {
		now = append(now, AgentState(a.now().(Agent)))
	}
	return now
}

type hello8 struct {
	Protocol          int           `json:"protocol"`
	Version           string        `json:"version"`
	Name              string        `json:"name"`
	System            System        `json:"system"`
	Products          []ToldProduct `json:"products"`
	Permissions       Permissions   `json:"permissions"`
	OthersMay         OthersMay     `json:"othersMay"`
	Sandbox           Sandbox       `json:"sandbox"`
	AgentLimit        int           `json:"agentLimit"`
	Prompt            string        `json:"prompt,omitzero"`
	Agents            []agent8      `json:"agents"`
	Terminals         []string      `json:"terminals"`
	Computer          Computer      `json:"computer"`
	Websites          int           `json:"websites"`
	GraphicsForAgents bool          `json:"graphicsForAgents"`
	People            []PersonMay   `json:"people"`
	AgentBrowser      AgentBrowser  `json:"agentBrowser"`
}

func (hello8) kind() string  { return Hello{}.kind() }
func (hello8) fromComputer() {}
func (m hello8) check() error {
	return first(between("protocol", m.Protocol, Browsing, Naming-1), m.now().(Hello).checkBrowses())
}
func (m hello8) now() Message {
	return Hello{Protocol: m.Protocol, Version: m.Version, Name: m.Name, System: m.System, Products: m.Products, Permissions: m.Permissions, OthersMay: m.OthersMay,
		Sandbox: m.Sandbox, AgentLimit: m.AgentLimit, Prompt: m.Prompt, Agents: agentsNow(m.Agents), Terminals: m.Terminals, Computer: m.Computer, Websites: m.Websites,
		GraphicsForAgents: m.GraphicsForAgents, People: m.People, AgentBrowser: m.AgentBrowser}
}

type start8 struct {
	Start   string     `json:"start"`
	Chat    string     `json:"chat"`
	Name    string     `json:"name"`
	Product Product    `json:"product"`
	Key     string     `json:"key"`
	Lasts   int        `json:"lasts"`
	Takes   string     `json:"takes"`
	By      Person     `json:"by"`
	Own     bool       `json:"own"`
	Prompt  string     `json:"prompt"`
	Browser ForBrowser `json:"browser"`
}

func (start8) kind() string   { return Start{}.kind() }
func (start8) fromServer()    {}
func (m start8) check() error { return m.now().(Start).check() }
func (m start8) now() Message {
	return Start{Start: m.Start, Chat: m.Chat, Name: m.Name, Product: m.Product, Key: m.Key, Lasts: m.Lasts, Takes: m.Takes, By: m.By, Own: m.Own, Prompt: m.Prompt,
		Browser: m.Browser, Agent: ClaudeCode}
}

type ask8 struct {
	Request    string   `json:"request"`
	Start      string   `json:"start"`
	Permission Asked    `json:"permission"`
	Exact      string   `json:"exact"`
	Folder     string   `json:"folder"`
	To         To       `json:"to"`
	Logins     []string `json:"logins"`
	Why        []Why    `json:"why"`
}

func (ask8) kind() string   { return AskPerson{}.kind() }
func (ask8) fromComputer()  {}
func (m ask8) check() error { return m.now().(AskPerson).check() }
func (m ask8) now() Message {
	return AskPerson{Request: m.Request, Start: m.Start, Permission: m.Permission, Exact: m.Exact, Folder: m.Folder, To: m.To, Logins: m.Logins, Why: m.Why}
}

type needs8 struct {
	Request string `json:"request"`
	Start   string `json:"start"`
	Kind    Need   `json:"kind"`
	Resets  string `json:"resets,omitzero"`
}

func (needs8) kind() string   { return Needs{}.kind() }
func (needs8) fromComputer()  {}
func (m needs8) check() error { return m.now().(Needs).check() }
func (m needs8) now() Message {
	return Needs{Request: m.Request, Start: m.Start, Kind: m.Kind, Resets: m.Resets}
}

// hello7 and start7 are those since Telling: nothing says which browser there is, and what it is for.
type hello7 struct {
	Protocol          int           `json:"protocol"`
	Version           string        `json:"version"`
	Name              string        `json:"name"`
	System            System        `json:"system"`
	Products          []ToldProduct `json:"products"`
	Permissions       Permissions   `json:"permissions"`
	OthersMay         OthersMay     `json:"othersMay"`
	Sandbox           Sandbox       `json:"sandbox"`
	AgentLimit        int           `json:"agentLimit"`
	Prompt            string        `json:"prompt,omitzero"`
	Agents            []agent8      `json:"agents"`
	Terminals         []string      `json:"terminals"`
	Computer          Computer      `json:"computer"`
	Websites          int           `json:"websites"`
	GraphicsForAgents bool          `json:"graphicsForAgents"`
	People            []PersonMay   `json:"people"`
}

func (hello7) kind() string  { return Hello{}.kind() }
func (hello7) fromComputer() {}
func (m hello7) check() error {
	return first(between("protocol", m.Protocol, Telling, Browsing-1), m.now().(Hello).checkTells())
}
func (m hello7) now() Message {
	return Hello{Protocol: m.Protocol, Version: m.Version, Name: m.Name, System: m.System, Products: m.Products, Permissions: m.Permissions, OthersMay: m.OthersMay,
		Sandbox: m.Sandbox, AgentLimit: m.AgentLimit, Prompt: m.Prompt, Agents: agentsNow(m.Agents), Terminals: m.Terminals, Computer: m.Computer, Websites: m.Websites,
		GraphicsForAgents: m.GraphicsForAgents, People: m.People}
}

type start7 struct {
	Start   string  `json:"start"`
	Chat    string  `json:"chat"`
	Name    string  `json:"name"`
	Product Product `json:"product"`
	Key     string  `json:"key"`
	Lasts   int     `json:"lasts"`
	Takes   string  `json:"takes"`
	By      Person  `json:"by"`
	Own     bool    `json:"own"`
	Prompt  string  `json:"prompt"`
}

func (start7) kind() string   { return Start{}.kind() }
func (start7) fromServer()    {}
func (m start7) check() error { return m.now().(Start).check() }
func (m start7) now() Message {
	return Start{Start: m.Start, Chat: m.Chat, Name: m.Name, Product: m.Product, Key: m.Key, Lasts: m.Lasts, Takes: m.Takes, By: m.By, Own: m.Own, Prompt: m.Prompt,
		Browser: noBrowser, Agent: ClaudeCode}
}

// noBrowser is what counts when CloudReady says nothing about it: then nobody there chose that agents of the product use one here.
var noBrowser = ForBrowser{Mode: BrowserOff}

type products5 struct {
	Products []Offered `json:"products"`
}

func (products5) kind() string   { return Products{}.kind() }
func (products5) fromServer()    {}
func (m products5) check() error { return m.now().(Products).check() }
func (m products5) now() Message {
	all := []ForProduct{}
	for _, p := range m.Products {
		all = append(all, ForProduct{ID: p.ID, Name: p.Name, Others: p.Others, People: p.People, Work: Open, Users: []Person{}})
	}
	return Products{all}
}

type hello5 struct {
	Protocol    int           `json:"protocol"`
	Version     string        `json:"version"`
	Name        string        `json:"name"`
	System      System        `json:"system"`
	Products    []ToldProduct `json:"products"`
	Permissions Permissions   `json:"permissions"`
	OthersMay   OthersMay     `json:"othersMay"`
	Sandbox     Sandbox       `json:"sandbox"`
	AgentLimit  int           `json:"agentLimit"`
	Prompt      string        `json:"prompt"`
	Agents      []agent8      `json:"agents"`
	Terminals   []string      `json:"terminals"`
}

func (hello5) kind() string  { return Hello{}.kind() }
func (hello5) fromComputer() {}
func (m hello5) check() error {
	return first(between("protocol", m.Protocol, Sharing, Telling-1), m.now().(Hello).checkShares())
}
func (m hello5) now() Message {
	return Hello{Protocol: m.Protocol, Version: m.Version, Name: m.Name, System: m.System, Products: m.Products, Permissions: m.Permissions, OthersMay: m.OthersMay,
		Sandbox: m.Sandbox, AgentLimit: m.AgentLimit, Prompt: m.Prompt, Agents: agentsNow(m.Agents), Terminals: m.Terminals}
}

type connected5 struct {
	Connection string `json:"connection"`
	Name       string `json:"name"`
	Runner     string `json:"runner"`
}

func (connected5) kind() string   { return Connected{}.kind() }
func (connected5) fromServer()    {}
func (m connected5) check() error { return m.now().(Connected).check() }
func (m connected5) now() Message {
	return Connected{Connection: m.Connection, Name: m.Name, Runner: m.Runner}
}

type start5 struct {
	Start   string  `json:"start"`
	Chat    string  `json:"chat"`
	Name    string  `json:"name"`
	Product Product `json:"product"`
	Key     string  `json:"key"`
	Lasts   int     `json:"lasts"`
	Takes   string  `json:"takes"`
	By      Person  `json:"by"`
	Own     bool    `json:"own"`
}

func (start5) kind() string   { return Start{}.kind() }
func (start5) fromServer()    {}
func (m start5) check() error { return m.now().(Start).check() }
func (m start5) now() Message {
	return Start{Start: m.Start, Chat: m.Chat, Name: m.Name, Product: m.Product, Key: m.Key, Lasts: m.Lasts, Takes: m.Takes, By: m.By, Own: m.Own, Browser: noBrowser, Agent: ClaudeCode}
}

type connected4 struct {
	Connection string `json:"connection"`
}

func (connected4) kind() string   { return Connected{}.kind() }
func (connected4) fromServer()    {}
func (m connected4) check() error { return id("connection", m.Connection) }
func (m connected4) now() Message { return Connected{Connection: m.Connection} }

type start4 struct {
	Start   string  `json:"start"`
	Chat    string  `json:"chat"`
	Name    string  `json:"name"`
	Product Product `json:"product"`
	Key     string  `json:"key"`
	Lasts   int     `json:"lasts"`
	Takes   string  `json:"takes"`
}

func (start4) kind() string   { return Start{}.kind() }
func (start4) fromServer()    {}
func (m start4) check() error { return m.now().(Start).checkOwn() }
func (m start4) now() Message {
	return Start{Start: m.Start, Chat: m.Chat, Name: m.Name, Product: m.Product, Key: m.Key, Lasts: m.Lasts, Takes: m.Takes, Own: true, Browser: noBrowser, Agent: ClaudeCode}
}

type hello4 struct {
	Protocol    int         `json:"protocol"`
	Version     string      `json:"version"`
	Name        string      `json:"name"`
	System      System      `json:"system"`
	Folder      string      `json:"folder"`
	Permissions Permissions `json:"permissions"`
	Sandbox     Sandbox     `json:"sandbox"`
	Agents      []agent8    `json:"agents"`
	Terminals   []string    `json:"terminals"`
}

func (hello4) kind() string  { return Hello{}.kind() }
func (hello4) fromComputer() {}
func (m hello4) check() error {
	return first(between("protocol", m.Protocol, Oldest, Sharing-1), line("folder", m.Folder, 0, maxFolder), m.now().(Hello).checkBoth())
}
func (m hello4) now() Message {
	return Hello{Protocol: m.Protocol, Version: m.Version, Name: m.Name, System: m.System, Folder: m.Folder, Permissions: m.Permissions, Sandbox: m.Sandbox,
		Agents: agentsNow(m.Agents), Terminals: m.Terminals}
}

type ask4 struct {
	Request    string `json:"request"`
	Start      string `json:"start"`
	Permission Asked  `json:"permission"`
	Exact      string `json:"exact"`
	Folder     string `json:"folder"`
}

func (ask4) kind() string   { return AskPerson{}.kind() }
func (ask4) fromComputer()  {}
func (m ask4) check() error { return m.now().(AskPerson).checkAsked() }
func (m ask4) now() Message {
	return AskPerson{Request: m.Request, Start: m.Start, Permission: m.Permission, Exact: m.Exact, Folder: m.Folder, To: ToPerson, Logins: []string{}, Why: []Why{}}
}

type answer9 struct {
	Request string `json:"request"`
	Allow   bool   `json:"allow"`
}

func (answer9) kind() string   { return Answer{}.kind() }
func (answer9) fromServer()    {}
func (m answer9) check() error { return id("request", m.Request) }
func (m answer9) now() Message { return Answer{Request: m.Request, Allow: m.Allow} }

// fitsCatalog refuses what a connection before Catalogs doesn't have, and a product where this version has none.
func fitsCatalog(m Message, version int) error {
	var product string
	scoped := true
	switch v := m.(type) {
	case RefreshModels:
		product = v.Product
	case ValidateChoice:
		product = v.Product
	case Catalog:
		product = v.Product
	case Validated:
		product = v.Product
	default:
		scoped = false
	}
	if scoped {
		if version == AccountPolicy {
			if err := id("product", product); err != nil {
				return err
			}
		} else if product != "" {
			return fmt.Errorf("product scope requires protocol 13")
		}
	}
	if version >= Catalogs {
		return nil
	}
	var p *Policy
	var kinds []Kind
	switch v := m.(type) {
	case RefreshModels, ValidateChoice, Catalog, Validated:
		return fmt.Errorf("catalog requires protocol 12")
	case Start:
		p = v.Policy
	case Refreshed:
		p = v.Policy
	case Apply:
		p = v.Policy
	case Inspect:
		p = v.Policy
	case Hello:
		kinds = v.Kinds
	case Kinds:
		kinds = v.Kinds
	case Runtime:
		return first(optional(v.Effort, legacyEffort), optional(v.RequestedEffort, legacyEffort))
	}
	if p != nil && p.Schema != 0 {
		return fmt.Errorf("policy requires protocol 12")
	}
	for _, k := range kinds {
		if k.Identity != "" || k.Adapter != "" || k.Stamp != "" {
			return fmt.Errorf("agent discovery requires protocol 12")
		}
	}
	return nil
}

// in gives a message as a connection of this version has it, and an error for one that it can't have.
func in(m Message, version int) (Message, error) {
	if err := fitsCatalog(m, version); err != nil {
		return nil, err
	}
	if version < Preferences {
		switch v := m.(type) {
		case Start:
			if v.Policy != nil || v.Role != "" {
				return nil, fmt.Errorf("personal policy requires protocol %d", Preferences)
			}
		case Runtime, Inspect, Impact, Apply, Refresh, Refreshed:
			return nil, fmt.Errorf("personal policy requires protocol %d", Preferences)
		case Hello:
			v.PreferredBrowser = ""
			m = v
		}
	}

	if version < ProductScoped || version == AccountPolicy {
		if answer, ok := m.(Answer); ok {
			if answer.By != "" {
				return nil, fmt.Errorf("this protocol does not support an operator delegation")
			}
			return answer9{Request: answer.Request, Allow: answer.Allow}, nil
		}
	}
	if version < Naming {
		switch m := m.(type) {
		case Kinds:
			return nil, fmt.Errorf("%s: a version before %d doesn't know it", m.kind(), Naming)
		case Start:
			if m.Agent != ClaudeCode {
				return nil, fmt.Errorf("another agent is nothing for a version before %d", Naming)
			}
		case Needs:
			return needs8{m.Request, m.Start, m.Kind, m.Resets}, nil
		}
	}
	switch {
	case version < Sharing:
		return before5(m)
	case version < Telling:
		return before6(m)
	}
	switch m := m.(type) {
	case Update:
		if version < Updating {
			return nil, fmt.Errorf("%s: a version before %d doesn't know it", m.kind(), Updating)
		}
	case Show, Prompt:
		return nil, fmt.Errorf("%s: only a version before %d knows it", m.kind(), Telling)
	case Start:
		if version < Browsing {
			return start7{m.Start, m.Chat, m.Name, m.Product, m.Key, m.Lasts, m.Takes, m.By, m.Own, m.Prompt}, nil
		}
		if version < Naming {
			return start8{m.Start, m.Chat, m.Name, m.Product, m.Key, m.Lasts, m.Takes, m.By, m.Own, m.Prompt, m.Browser}, nil
		}
	case Agent:
		if version < Naming {
			return agents8([]AgentState{AgentState(m)})[0], nil
		}
	case AskPerson:
		if version < Naming {
			return ask8{m.Request, m.Start, m.Permission, m.Exact, m.Folder, m.To, m.Logins, m.Why}, nil
		}
	case Hello:
		if version < Browsing {
			return hello7{m.Protocol, m.Version, m.Name, m.System, m.Products, m.Permissions, m.OthersMay, m.Sandbox, m.AgentLimit, m.Prompt, agents8(m.Agents), m.Terminals,
				m.Computer, m.Websites, m.GraphicsForAgents, m.People}, nil
		}
		if version < Naming {
			return hello8{m.Protocol, m.Version, m.Name, m.System, m.Products, m.Permissions, m.OthersMay, m.Sandbox, m.AgentLimit, m.Prompt, agents8(m.Agents), m.Terminals,
				m.Computer, m.Websites, m.GraphicsForAgents, m.People, m.AgentBrowser}, nil
		}
	}
	return m, nil
}

// before6 is that for one before Telling.
func before6(m Message) (Message, error) {
	switch m := m.(type) {
	case Products:
		all := []Offered{}
		for _, p := range m.Products {
			all = append(all, Offered{p.ID, p.Name, p.Others, p.People})
		}
		return products5{all}, nil
	case Connected:
		return connected5{m.Connection, m.Name, m.Runner}, nil
	case Start:
		return start5{m.Start, m.Chat, m.Name, m.Product, m.Key, m.Lasts, m.Takes, m.By, m.Own}, nil
	case Hello:
		return hello5{m.Protocol, m.Version, m.Name, m.System, m.Products, m.Permissions, m.OthersMay, m.Sandbox, m.AgentLimit, m.Prompt, agents8(m.Agents), m.Terminals}, nil
	case Agent:
		return agents8([]AgentState{AgentState(m)})[0], nil
	case AskPerson:
		return ask8{m.Request, m.Start, m.Permission, m.Exact, m.Folder, m.To, m.Logins, m.Why}, nil
	case Usage, Update:
		return nil, fmt.Errorf("%s: a version before %d doesn't know it", m.kind(), Telling)
	}
	return m, nil
}

// before5 is that for one before Sharing.
func before5(m Message) (Message, error) {
	switch m := m.(type) {
	case Connected:
		return connected4{m.Connection}, nil
	case Start:
		if !m.Own {
			return nil, fmt.Errorf("an agent of someone else is nothing for a version before %d", Sharing)
		}
		return start4{m.Start, m.Chat, m.Name, m.Product, m.Key, m.Lasts, m.Takes}, nil
	case Hello:
		agents := slices.Clone(m.Agents)
		for i := range agents {
			agents[i] = agents[i].before()
		}
		return hello4{m.Protocol, m.Version, m.Name, m.System, m.Folder, m.Permissions, m.Sandbox, agents8(agents), m.Terminals}, nil
	case Agent:
		return agents8([]AgentState{AgentState(m).before()})[0], nil
	case AskPerson:
		if m.To != ToPerson { // there it would be put to the person of the chat
			return nil, fmt.Errorf("a question for who runs the computer is nothing for a version before %d", Sharing)
		}
		return ask4{m.Request, m.Start, m.Permission, m.Exact, m.Folder}, nil
	case Products, Called, Show, Answered, ProductsHere, Prompt, Leave, Migrate, Usage, Update:
		return nil, fmt.Errorf("%s: a version before %d doesn't know it", m.kind(), Sharing)
	}
	return m, nil
}

func (a AgentState) before() AgentState {
	if a.Reason == NotShared {
		a.Reason = Other
	}
	if a.State == CutOff {
		a.State = Stopped
	}
	return a
}
