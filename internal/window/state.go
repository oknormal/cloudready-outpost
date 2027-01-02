// Package window has the two windows of Outpost, the small one at the icon and that of the settings: what they show, and what can be pressed in them. The
// page is the same in both and on every system, and what holds it is different. On Linux that is a program of its own, cmd/outpost-window, because the main one has to stay without shared libraries.
//
// The page knows nothing by itself. It gets a State, shows it, and gives an Action back when something is pressed. All words that depend on something
// come from the State. They can have names and commands from outside in them, so the page only ever puts them in as text.
package window

// State is all that the windows show, at one moment. The small one has all but the Settings.
type State struct {
	// Name is that of this Outpost, as the site has it.
	Name string `json:"name"`
	// Line is below the name, such as "3 of 6 agents, 2 working", with what is paused.
	Line string `json:"line"`
	// Status is beside the name, such as "Connected" or "2 need you".
	Status Status `json:"status"`
	// Question comes before everything else: while there is one, the small window has only that.
	Question *Question `json:"question,omitempty"`
	// Trouble is why no agent can start, such as "Logged out".
	Trouble *Trouble `json:"trouble,omitempty"`
	// Asks are answered in the window: a push of the agent of someone else, or whether an agent may start.
	Asks []Question `json:"asks,omitempty"`
	// Joining are questions about products that the person closed, such as "Connect this computer to Shop?". AskProducts brings them back.
	Joining []Joining `json:"joining,omitempty"`
	// Needs are agents that wait for the person, of all products. They aren't in Products.
	Needs []Agent `json:"needs,omitempty"`
	// Products have all other agents. One without agents isn't there.
	Products []Product `json:"products,omitempty"`
	// Terminals are agents of the person that run in terminals, and can be migrated.
	Terminals []Terminal `json:"terminals,omitempty"`
	Settings  Settings   `json:"settings"`
	// Ending says that Outpost stops its agents and then ends, so nothing can be pressed any more.
	Ending bool `json:"ending,omitempty"`
}

// Tone is the colour of a word. The word always says the same, for those who don't see the colour.
type Tone string

const (
	Quiet Tone = ""     // gray
	Good  Tone = "good" // green: connected, working
	Held  Tone = "held" // orange: not connected
	Bad   Tone = "bad"  // red: needs the person
)

// Status is a word with a colour.
type Status struct {
	Text string `json:"text"`
	Tone Tone   `json:"tone,omitempty"`
}

// Trouble is said in place of the agents, or above them.
type Trouble struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	// Button is what helps, if anything does.
	Button *Button `json:"button,omitempty"`
}

// Button is TryAgain, LogIn or FinishMove.
type Button struct {
	Do    Do     `json:"do"`
	Label string `json:"label"`
	Main  bool   `json:"main,omitempty"` // it is blue
}

// Product is a heading with the agents below it.
type Product struct {
	Name   string  `json:"name"`
	Agents []Agent `json:"agents"`
}

// Agent is one that is here.
type Agent struct {
	// ID is that of its start.
	ID string `json:"id"`
	// Name is that of its chat on the site. Of someone else's agent it says whose it is.
	Name  string `json:"name"`
	Doing Status `json:"doing"`
	// Chat says that OpenChat opens its chat. Never for the agent of someone else.
	Chat bool `json:"chat,omitempty"`
	// Page says that OpenPage has something to show.
	Page bool `json:"page,omitempty"`
	// Lost says that it didn't come back when it was started again. There is nothing to stop then, and Seen takes it away.
	Lost bool `json:"lost,omitempty"`
	// Note is a sentence below it, about what was ended for its memory lately.
	Note string `json:"note,omitempty"`
}

// Joining is a product that the person has to answer something about.
type Joining struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Terminal is an agent of the person in a terminal. Only the site knows which chat it is in.
type Terminal struct {
	ID     string `json:"id"`
	Folder string `json:"folder"`
	// Asked says that it moves once it has finished its task, because the person pressed that.
	Asked bool `json:"asked,omitempty"`
}

// Question is something that the person answers in the window.
type Question struct {
	// ID is part of the answer, so that it can't count for another question.
	ID    string `json:"id"`
	Title string `json:"title"`
	// Exact is the command that is asked about. The page also shows the characters in it that nobody would see.
	Exact string `json:"exact,omitempty"`
	// Texts are its paragraphs.
	Texts []string `json:"texts,omitempty"`
	// Pick is a folder that is suggested, with a way to another one.
	Pick *Pick `json:"pick,omitempty"`
	// Folders are products and where they are, each with a way to another folder.
	Folders []Folder `json:"folders,omitempty"`
	// Items can be chosen, such as the projects that move. What is chosen is part of the answer.
	Items []Item `json:"items,omitempty"`
	// Wrong is what went wrong, and Said what a program wrote about that.
	Wrong string `json:"wrong,omitempty"`
	Said  string `json:"said,omitempty"`
	// Checks show observed progress and results without any selectable controls.
	Checks []Check `json:"checks,omitempty"`
	// Problems is a safe troubleshooting prompt, built without raw agent output.
	Problems string `json:"problems,omitempty"`
	// Facts are what a test found.
	Facts []Fact `json:"facts,omitempty"`
	// Note is below all of that, in small.
	Note    string   `json:"note,omitempty"`
	Answers []Choice `json:"answers"`
}

// Choice is one of the answers of a Question.
type Choice struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Main  bool   `json:"main,omitempty"` // it is blue
	Link  bool   `json:"link,omitempty"` // it looks like a link, such as "Later"
	// Counts says that the number of chosen items is part of the label, as in "Move 2 projects". It can't be pressed without any.
	Counts bool `json:"counts,omitempty"`
}

// Check is a capability test observation, with its outcome and explanation.
type Check struct {
	Commands   []Check `json:"commands,omitempty"`
	PolicyOnly bool    `json:"policyOnly,omitempty"`
	Prompt     string  `json:"prompt,omitempty"`
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	State      string  `json:"state"`
	Detail     string  `json:"detail,omitempty"`
}

// Fact is one line of what a test found, such as "Asks before edits and commands" and "Yes".
type Fact struct {
	What string `json:"what"`
	Is   string `json:"is"`
}

// Pick is the folder of a question.
type Pick struct {
	Path  string `json:"path"`
	About string `json:"about,omitempty"`
	// Wrong is why the last one that was chosen can't be used.
	Wrong string `json:"wrong,omitempty"`
}

// Item can be chosen.
type Item struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	About  string `json:"about,omitempty"`
	Chosen bool   `json:"chosen,omitempty"`
}

// Folder is a product and where it is.
type Folder struct {
	// ID is that of the product.
	ID   string `json:"id"`
	Name string `json:"name"`
	// About is its folder, or which projects its agents worked in.
	About string `json:"about,omitempty"`
	// Own says that no other product is in it.
	Own           bool `json:"own,omitempty"`
	Disconnecting bool `json:"disconnecting,omitempty"`
}

// Pairing is a product and folder under review, or a code entry in progress.
type Pairing struct {
	ID        string `json:"id,omitempty"`
	Product   string `json:"product,omitempty"`
	ProductID string `json:"productId,omitempty"`
	Folder    string `json:"folder,omitempty"`
	About     string `json:"about,omitempty"`
	Rotation  bool   `json:"rotation,omitempty"`
	Upgrade   bool   `json:"upgrade,omitempty"`
	Target    string `json:"target,omitempty"`
	Busy      bool   `json:"busy,omitempty"`
	Wrong     string `json:"wrong,omitempty"`
}

type ProductAccess struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Status        Status        `json:"status"`
	Active        bool          `json:"active"`
	Upgrading     bool          `json:"upgrading,omitempty"`
	Disconnecting bool          `json:"disconnecting,omitempty"`
	Folder        string        `json:"folder"`
	Sandbox       string        `json:"sandbox"`
	Allowed       bool          `json:"allowed"`
	CanAllow      bool          `json:"canAllow"`
	Grant         string        `json:"grant,omitempty"`
	Users         []ProductUser `json:"users,omitempty"`
	Operator      string        `json:"operator,omitempty"`
	Wrong         string        `json:"wrong,omitempty"`
}

type ProductUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ProductUpgrade struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Ready bool   `json:"ready"`
	Why   string `json:"why,omitempty"`
}

// Settings are what the window of the settings has.
type Settings struct {
	Legacy         bool             `json:"legacy,omitempty"`
	CanPair        bool             `json:"canPair,omitempty"`
	CanPickPairing bool             `json:"canPickPairing,omitempty"`
	Pairing        Pairing          `json:"pairing"`
	Connections    []ProductAccess  `json:"connections,omitempty"`
	Upgrades       []ProductUpgrade `json:"upgrades,omitempty"`
	// Question comes from something that was pressed in the settings, such as which projects move. While there is one, nothing else there can be pressed.
	Question *Question `json:"question,omitempty"`
	// Limit is how many agents run at a time, and MostAgents the highest that it can be.
	Limit      int `json:"limit"`
	MostAgents int `json:"mostAgents"`
	// Memory is how much all agents can use together. It is nil where nobody knows how much there is.
	Memory *Memory `json:"memory,omitempty"`
	// Groups are the permissions, those for agents of others and the sandbox, each below its heading.
	Groups []Group `json:"groups,omitempty"`
	// Agents are those that this computer has.
	Agents Agents `json:"agents"`
	// Browser is the one that agents use themselves.
	Browser Browser `json:"browser"`
	// Users are the others who can use the products, and Own the settings that each of them can have for themselves, without a value.
	Users []Users   `json:"users,omitempty"`
	Own   []Setting `json:"own,omitempty"`
	// Restart is there while agents have earlier settings than these.
	Restart *Restart `json:"restart,omitempty"`
	// Folders are those of the products, and Shared says in short that some are in the same one, such as "2 share a folder".
	Folders []Folder `json:"folders,omitempty"`
	Shared  string   `json:"shared,omitempty"`
	// FolderWrong is why a request to disconnect a product failed.
	FolderWrong string `json:"folderWrong,omitempty"`
	// Wrong is why the last change couldn't be saved. What has a text of its own for that, such as FolderWrong, isn't here.
	Wrong string `json:"wrong,omitempty"`
	// Moves are projects that moved into the folder of their product, and that can move back.
	Moves []Moved `json:"moves,omitempty"`
	// Refused are websites that agents couldn't open. The person can add each to the list.
	Refused []string `json:"refused,omitempty"`
	// Update is the version of Outpost and whether there is a newer one.
	Update *Update `json:"update,omitempty"`
	// Locked says that nothing here can be changed now, such as when the settings file is broken.
	Locked bool `json:"locked,omitempty"`
	// Off says Outpost has no connection.
	Off bool `json:"off,omitempty"`
}

// Memory is the memory limit of all agents.
type Memory struct {
	// Value is "automatic", "own" or "off".
	Value string `json:"value"`
	// GB is the limit now, or the automatic one while it is off. Most is how much this computer has.
	GB   int `json:"gb"`
	Most int `json:"most"`
	// Text says what the limit means, and Note what it can't do on this system.
	Text string `json:"text"`
	Note string `json:"note,omitempty"`
}

// Agents is what the page about the agents of this computer has.
type Agents struct {
	Refreshing  bool   `json:"refreshing,omitempty"`
	RefreshNote string `json:"refreshNote,omitempty"`
	// On are those that are turned on, and Off the others: those that the person turned off, and those that were only found.
	On  []Kind `json:"on"`
	Off []Kind `json:"off,omitempty"`
	// Note is below them, such as why no other one can run here.
	Note string `json:"note,omitempty"`
	// Adds says that others can be added, and Login that the form for that has the folder with the login, because the sandbox closes everything else.
	Adds  bool `json:"adds,omitempty"`
	Login bool `json:"login,omitempty"`
	// Changes says that one can be tested now: no other test runs, and nothing is Locked.
	Changes bool `json:"changes,omitempty"`
	// Test is the test of one of them, in place of the list: how far it is, what it found, or what it asks. Form is what that agent was added with, for ChangeIt.
	Test *Question `json:"test,omitempty"`
	Form *Typed    `json:"form,omitempty"`
	// Wrong is why what was typed wasn't taken.
	Wrong string `json:"wrong,omitempty"`
}

// ChangeIt is the answer to Agents.Test that ends it and opens the form again.
const ChangeIt = "change"

// Kind is an agent that the computer has.
type Kind struct {
	Warning string `json:"warning,omitempty"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Doing   Status `json:"doing"`
	Command string `json:"command,omitempty"`
	// Note says more about how it is, such as which permission it can't keep.
	Note string `json:"note,omitempty"`
	// Icon identifies a built-in logo. First marks the default agent.
	Icon  string `json:"icon,omitempty"`
	First bool   `json:"first,omitempty"`
	// Added says that it can be tested and removed: it is on the list, and Outpost has no code for it.
	Added bool `json:"added,omitempty"`
	// Needs says that the person has to say where its login is before it is turned on, in the form with Form.
	Needs bool   `json:"needs,omitempty"`
	Form  *Typed `json:"form,omitempty"`
}

// Typed is what the person types about an agent. The command is a line, and no shell ever reads it.
type Typed struct {
	Command string `json:"command"`
	Name    string `json:"name"`
	Login   string `json:"login,omitempty"`
}

// Browser is what the page about the browser of agents has.
type Browser struct {
	// Use is whether they use one, and Preferred which.
	Use       Setting `json:"use"`
	Preferred Setting `json:"preferred"`
	// About has a text for each value of Preferred, in that order.
	About []About `json:"about"`
	// Other is what the person wrote for "other". Set with OtherBrowser changes it, and chooses it.
	Other string `json:"other,omitempty"`
	// Wrong is why the last text wasn't taken.
	Wrong string `json:"wrong,omitempty"`
}

// OtherBrowser is the ID of a Set whose value is Browser.Other.
const OtherBrowser = "other-browser"

// About is what there is to say about a value. Held is why it doesn't work now, and Cant says that it can't be chosen.
type About struct {
	Value string `json:"value"`
	Text  string `json:"text"`
	Held  string `json:"held,omitempty"`
	Cant  bool   `json:"cant,omitempty"`
}

// Update is the version, and Text says whether it is the newest. Late says that it isn't, and Offered that the newer one can be installed. Checks says that
// Check now is there, and Checking that Outpost looks already. Itself is the setting whether Outpost updates by itself. It isn't there when it can't.
// Phase is downloading, checking or installing while work happens. Downloaded and Total
// describe the current download; zero Total means that its size is unknown.
type Update struct {
	Phase      string   `json:"phase,omitempty"`
	Downloaded int64    `json:"downloaded,omitempty"`
	Total      int64    `json:"total,omitempty"`
	Version    string   `json:"version"`
	Text       string   `json:"text"`
	Late       bool     `json:"late,omitempty"`
	Offered    bool     `json:"offered,omitempty"`
	Checks     bool     `json:"checks,omitempty"`
	Checking   bool     `json:"checking,omitempty"`
	Itself     *Setting `json:"itself,omitempty"`
}

// Users are those of one product. More says that not all of them are here.
type Users struct {
	Product string `json:"product"`
	All     []User `json:"all"`
	More    string `json:"more,omitempty"`
}

// User is one of them.
type User struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Own says that they have permissions of their own, and Is what counts for them now, in the order of Settings.Own.
	Own bool     `json:"own,omitempty"`
	Is  []string `json:"is"`
}

// Restart offers to start agents again that have earlier settings.
type Restart struct {
	Agents int    `json:"agents"`
	Title  string `json:"title"`
	Text   string `json:"text"`
	Label  string `json:"label"` // of its button
}

// Moved is a move that can be undone.
type Moved struct {
	ID    string `json:"id"`
	Name  string `json:"name"` // of the product
	About string `json:"about"`
}

// Group is some settings below a heading.
type Group struct {
	Name     string    `json:"name"`
	Settings []Setting `json:"settings"`
	// Notes are below them, such as from when on a change counts.
	Notes []string `json:"notes,omitempty"`
}

// Setting is one that has some values to choose from.
type Setting struct {
	// ID is what Set gives back, such as the flag of a permission.
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Value  string  `json:"value"`
	Values []Value `json:"values"`
	// Gray says that it doesn't count now, such as one of the sandbox while that is off.
	Gray bool `json:"gray,omitempty"`
}

// Value is one that a setting can have.
type Value struct {
	Value string `json:"value"`
	Label string `json:"label"`
}
