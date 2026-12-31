package protocol

import (
	"embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// CloudReady has the same files, in packages/shared/examples/outpost, and reads them in its own tests.
//
//go:embed examples/*.json
var files embed.FS

func example(t *testing.T, name string, into any) {
	t.Helper()
	data, err := files.ReadFile("examples/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, a, b []byte) {
	t.Helper()
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil || !reflect.DeepEqual(x, y) {
		t.Errorf("came back different:\n%s\n%s", a, b)
	}
}

func reads[M Message](t *testing.T, file string, version int, read func([]byte, int) (M, error), kinds ...string) {
	var all []jsontext.Value
	example(t, file, &all)
	seen := map[string]bool{}
	for _, one := range all {
		version := version
		var hello struct {
			Type     string  `json:"type"`
			Protocol int     `json:"protocol"`
			Agent    *string `json:"agent"`
		}
		if json.Unmarshal(one, &hello) == nil && hello.Protocol != 0 {
			version = hello.Protocol
		} else if hello.Type == (Prompt{}).kind() { // only a version before Telling has it
			version = Sharing
		} else if hello.Agent == nil && (hello.Type == (Agent{}).kind() || hello.Type == (AskPerson{}).kind()) { // so does one before Naming
			version = Browsing
		}
		m, err := read(one, version)
		if err != nil {
			t.Errorf("%v\n%s", err, one)
			continue
		}
		seen[m.kind()] = true
		data, err := Write(m, version)
		if err != nil {
			t.Error(err)
		}
		if slices.Contains(data, '\n') {
			t.Errorf("more than one line: %s", data)
		}
		same(t, one, data)
	}
	for _, kind := range kinds {
		if !seen[kind] {
			t.Errorf("%s has no example of %q", file, kind)
		}
	}
}

func TestReadsTheExamples(t *testing.T) {
	reads(t, "from-server.json", AccountPolicy, ReadFromServer, "connected", "products", "called", "start", "key", "name", "stop", "interrupt", "notify", "end", "answer", "choose")
	reads(t, "from-server-5.json", Sharing, ReadFromServer, "connected", "start", "products", "show")
	reads(t, "from-computer.json", AccountPolicy, ReadFromComputer, "hello", "agent", "ask", "answered", "products", "kinds", "prompt", "usage", "update", "leave", "needs", "withdraw", "new-key", "wake", "terminals", "blocked", "ended", "alive")
}

func TestReadsWhatIsInThem(t *testing.T) {
	var all []jsontext.Value
	example(t, "from-server.json", &all)
	m, err := ReadFromServer(all[5], AccountPolicy)
	if err != nil {
		t.Fatal(err)
	}
	want := Start{
		Start: "start_q4z8nw2kfy7cx5hb9mtj", Chat: "chat_m3vb7tq2xk9wd4hn8rpz", Name: "Agent interactions",
		Product: Product{ID: "prod_w5h9kx3nq7tb2mdz8vfr", Name: "CloudReady"},
		Key:     "3f9a1c7e5b2d4860af13c92e7b6d5048", Lasts: 600_000,
		By: Person{ID: "person_7c2xk9wd4hn8rpzvb3tq", Name: "Sam Rivera"}, Own: true,
		Prompt:  "This computer has an RTX 4090.\nUse it for training and for rendering videos.",
		Browser: ForBrowser{Mode: BrowserWrite, Instructions: "Our listings are in German.\nSave drafts, and publish only when the person says so."},
		Agent:   "codex",
	}
	if m != want {
		t.Errorf("got %+v", m)
	}
}

func TestRefuses(t *testing.T) {
	var refused struct {
		FromServer []struct {
			Why     string         `json:"why"`
			Message jsontext.Value `json:"message"`
		} `json:"fromServer"`
		FromComputer []struct {
			Why     string         `json:"why"`
			Message jsontext.Value `json:"message"`
		} `json:"fromComputer"`
	}
	example(t, "refused.json", &refused)
	if len(refused.FromServer) == 0 || len(refused.FromComputer) == 0 {
		t.Fatal("no examples")
	}
	for _, r := range refused.FromServer {
		if m, err := ReadFromServer(r.Message, AccountPolicy); err == nil {
			t.Errorf("%s: read as %+v", r.Why, m)
		}
	}
	for _, r := range refused.FromComputer {
		if m, err := ReadFromComputer(r.Message, AccountPolicy); err == nil {
			t.Errorf("%s: read as %+v", r.Why, m)
		}
	}
}

func TestRefusesWhatAFileCantHave(t *testing.T) {
	for why, data := range map[string]string{
		"nothing":           ``,
		"null":              `null`,
		"half a message":    `{"type":"stop","start":"start_a"`,
		"two messages":      `{"type":"stop","start":"start_a"}{"type":"stop","start":"start_b"}`,
		"a field twice":     `{"type":"stop","start":"start_a","start":"start_b"}`,
		"half a character":  `{"type":"name","start":"start_a","name":"\ud83d"}`,
		"more than allowed": `{"type":"stop","start":"start_a"` + strings.Repeat(" ", MaxFromServer) + `}`,
	} {
		if m, err := ReadFromServer([]byte(data), AccountPolicy); err == nil {
			t.Errorf("%s: read as %+v", why, m)
		}
	}
}

func TestAnErrorDoesntSayTheKey(t *testing.T) {
	const secret = "SECRETSECRETSECRETSECRETSECRET99"
	for _, data := range []string{
		`{"type":"key","start":"start_a","key":"` + secret + `","lasts":1}`,
		`{"type":"key","start":"start_a","key":["` + secret + `"],"lasts":1}`,
		`{"type":"key","start":"start_a","` + secret + `":"","lasts":1}`,
	} {
		if _, err := ReadFromServer([]byte(data), AccountPolicy); err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("got %v", err)
		}
	}
}

func TestCountsCharactersAndNotBytes(t *testing.T) {
	ask := AskPerson{Request: "request_a", Start: "start_a", Permission: AskedCommands, Exact: strings.Repeat("💻", MaxExact), Folder: "~/a", To: ToPerson, Logins: []string{}}
	if _, err := Write(ask, AccountPolicy); err != nil {
		t.Error(err)
	}
	ask.Exact += "a"
	if _, err := Write(ask, AccountPolicy); err == nil {
		t.Error("wrote a command that is too long")
	}
	ask.Exact = "echo \xff"
	if _, err := Write(ask, AccountPolicy); err == nil {
		t.Error("wrote a command that would arrive as another one")
	}
}

func TestThePromptIsLinesOfText(t *testing.T) {
	for _, good := range []string{"", "One line", "Two\n\tlines", strings.Repeat("💻", MaxPrompt)} {
		m := Start{Start: "start_a", Chat: "chat_a", Product: Product{"prod_a", "Shop"}, Key: strings.Repeat("a", 32), Lasts: 1, By: Person{"person_a", "Sam"}, Own: true, Prompt: good,
			Browser: ForBrowser{Mode: BrowserRead, Instructions: good}}
		if _, err := Write(m, AccountPolicy); err != nil {
			t.Error(err)
		}
	}
	for _, bad := range []string{strings.Repeat("a", MaxPrompt+1), "a\r\nb", "a\rb", "a\x00b", "\x1b[2J", "a\u0085b", "a\x7f", "half \xff"} {
		if _, err := Write(Prompt{bad}, Sharing); err == nil || strings.Contains(err.Error(), bad) {
			t.Errorf("%.20q: %v", bad, err)
		}
		if err := (ForBrowser{Mode: BrowserRead, Instructions: bad}).check(); err == nil || strings.Contains(err.Error(), bad) {
			t.Errorf("for the browser, %.20q: %v", bad, err)
		}
	}
}

func TestNoMoreThanFit(t *testing.T) {
	people, may := make([]Person, MaxUsers), make([]PersonMay, MaxPeople)
	for i := range people {
		people[i] = Person{ID: fmt.Sprintf("person_%d", i), Name: "Nora"}
		may[i] = PersonMay{people[i].ID, Ask, Ask, Ask, Ask, Ask, AskRunner, AskRunner}
	}
	products := func(users []Person) Products {
		return Products{[]ForProduct{{ID: "prod_a", Name: "Shop", Others: Everyone, People: len(users), Work: Open, Users: users}}}
	}
	hello := func(may []PersonMay) Hello {
		return Hello{Protocol: AccountPolicy, Version: "0.6.0", Name: "desk", System: Linux, Sandbox: SandboxOn, AgentLimit: 6, OthersMay: OthersMay{AskRunner, AskThem}, People: may, AgentBrowser: NoAgentBrowser,
			Permissions: Permissions{Allow, Allow, Allow, Allow, Allow, Allow, Ask, Ask}}
	}
	for _, fits := range []Message{products(people), hello(may)} {
		if _, err := Write(fits, AccountPolicy); err != nil {
			t.Error(err)
		}
	}
	for _, more := range []Message{products(append(people, people[0])), hello(append(may, may[0]))} {
		if _, err := Write(more, AccountPolicy); err == nil {
			t.Errorf("wrote a %s with more people than fit", more.kind())
		}
	}
}

func TestSetup(t *testing.T) {
	var all map[string]map[string]jsontext.Value
	example(t, "setup.json", &all)
	plain[Look](t, all["look"]["asks"])
	plain[Looked](t, all["look"]["gets"])
	plain[Connect](t, all["connect"]["asks"])
	plain[ConnectedAs](t, all["connect"]["gets"])
	plain[LogIn](t, all["login"]["asks"])
	plain[LogInCode](t, all["login"]["gets"])
	plain[LoggedInAs](t, all["loggedIn"]["gets"])
	plain[Speaks](t, all["protocol"]["gets"])

	if _, err := ReadPlain[Looked]([]byte(`{"account":"sam@example.com","product":{"id":"prod_1","name":"Shop"}}`)); err == nil {
		t.Error("read an answer with a product")
	}
	for why, look := range map[string]string{
		"without the protocol": `{"key":"7f3ab81c04d94e65a2c7f90b13e8d652"}`,
		"with another one":     `{"key":"7f3ab81c04d94e65a2c7f90b13e8d652","protocol":1}`,
	} {
		if _, err := ReadPlain[Look]([]byte(look)); err == nil {
			t.Errorf("read a look %s", why)
		}
	}
	for _, bad := range []string{`{"login":"../account","code":"KDRT-4821","lasts":1}`, `{"login":"login_1","code":"KDRT 4821","lasts":1}`} {
		if _, err := ReadPlain[LogInCode]([]byte(bad)); err == nil {
			t.Errorf("read %s", bad)
		}
	}
	connect := Connect{Key: strings.Repeat("a", 32), Credential: NewCredential(), Name: "a", System: MacOS}
	if _, err := WritePlain(connect); err != nil {
		t.Error(err)
	}
	if NewCredential() == connect.Credential {
		t.Error("the same credential twice")
	}
}

func plain[T Plain](t *testing.T, data []byte) {
	t.Helper()
	m, err := ReadPlain[T](data)
	if err != nil {
		t.Errorf("%v\n%s", err, data)
		return
	}
	back, err := WritePlain(m)
	if err != nil {
		t.Error(err)
	}
	same(t, data, back)
}

func TestLine(t *testing.T) {
	for in, want := range map[string]string{
		"  two\n\tlines ":  "two lines",
		"turned\u202eback": "turned back",
		"half \xff":        "half \uFFFD",
		"äöü💻äöü💻":         "äöü💻äö…",
		"":                 "",
	} {
		got := Line(in, 7)
		if want == "two lines" || want == "turned back" {
			got = Line(in, 20)
		}
		if got != want {
			t.Errorf("%q became %q", in, got)
		}
		if err := line("it", got, 0, 20); err != nil {
			t.Error(err)
		}
	}
}

// A CloudReady before Naming only knows Claude Code: it starts nothing else, and hears nothing about others.
func TestSpeaksWithOneBeforeNaming(t *testing.T) {
	start := Start{Start: "start_a", Chat: "chat_a", Product: Product{"prod_a", "Shop"}, Key: strings.Repeat("a", 32), Lasts: 1, By: Person{"person_a", "Sam"}, Own: true,
		Browser: ForBrowser{Mode: BrowserRead}, Agent: ClaudeCode}
	data, err := Write(start, Browsing)
	if err != nil || strings.Contains(string(data), "agent") {
		t.Fatalf("wrote %s, %v", data, err)
	}
	if m, err := ReadFromServer(data, Browsing); err != nil || m.(Start) != start {
		t.Errorf("read %+v, %v", m, err)
	}
	if m, err := ReadFromServer(data, Naming); err == nil {
		t.Errorf("read as %+v", m)
	}
	start.Agent = "quill"
	if data, err := Write(start, Browsing); err == nil {
		t.Errorf("wrote %s", data)
	}
	if data, err := Write(Kinds{[]Kind{}}, Browsing); err == nil {
		t.Errorf("wrote %s", data)
	}
	for reason, want := range map[Reason]string{NoAgent: "not-installed", Limit: "other", CantKeep: "other", NotLoggedIn: "not-logged-in"} {
		m := Agent{Start: "start_a", State: Failed, Reason: reason, Agent: "quill"}
		if reason == CantKeep {
			m.Permission = AskedEdit
		}
		for version := Oldest; version < Naming; version++ {
			data, err := Write(m, version)
			if err != nil {
				t.Fatal(err)
			}
			same(t, []byte(`{"type":"agent","start":"start_a","state":"failed","reason":"`+want+`"}`), data)
			hello := Hello{Protocol: version, Version: "0.9.0", Name: "desk", System: Linux, Sandbox: SandboxOn, AgentLimit: 6, OthersMay: OthersMay{AskRunner, AskThem},
				Permissions: Permissions{Allow, Allow, Allow, Allow, Allow, Allow, Ask, Ask}, AgentBrowser: NoAgentBrowser, Agents: []AgentState{AgentState(m)}}
			data, err = Write(hello, version)
			if err != nil || strings.Contains(string(data), "quill") || strings.Contains(string(data), "kinds") || !strings.Contains(string(data), want) {
				t.Errorf("version %d: wrote %s, %v", version, data, err)
			}
			if _, err := ReadFromComputer(data, version); err != nil {
				t.Error(err)
			}
		}
	}
	data, err = Write(Needs{Request: "request_a", Start: "start_a", Kind: TurnFailed, Says: "Overloaded."}, Browsing)
	if err != nil || strings.Contains(string(data), "says") {
		t.Errorf("wrote %s, %v", data, err)
	}
	ask := AskPerson{Request: "request_a", Start: "start_a", Permission: AskedCommands, Exact: "make", Folder: "~/a", To: ToPerson, Agent: "quill"}
	if data, err = Write(ask, Browsing); err != nil || strings.Contains(string(data), "quill") {
		t.Errorf("wrote %s, %v", data, err)
	}
}

// A CloudReady before Browsing says nothing about a browser, so an agent gets none, and hears nothing about the one here.
func TestSpeaksWithOneBeforeBrowsing(t *testing.T) {
	for version := Oldest; version < Browsing; version++ {
		start := Start{Start: "start_a", Chat: "chat_a", Product: Product{"prod_a", "Shop"}, Key: strings.Repeat("a", 32), Lasts: 1, By: Person{"person_a", "Sam"}, Own: true,
			Browser: ForBrowser{Mode: BrowserWrite, Instructions: "Open our listings."}, Agent: ClaudeCode}
		data, err := Write(start, version)
		if err != nil || strings.Contains(string(data), "browser") || strings.Contains(string(data), "listings") {
			t.Errorf("wrote %s, %v", data, err)
		}
		m, err := ReadFromServer(data, version)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.(Start).Browser; got != (ForBrowser{Mode: BrowserOff}) {
			t.Errorf("version %d gives an agent a browser: %+v", version, got)
		}
		if m, err := ReadFromServer(data, AccountPolicy); err == nil {
			t.Errorf("read as %+v", m)
		}
		if data, err = Write(start, AccountPolicy); err != nil {
			t.Fatal(err)
		}
		if m, err := ReadFromServer(data, version); err == nil {
			t.Errorf("version %d read %+v", version, m)
		}

		hello := Hello{Protocol: version, Version: "0.8.0", Name: "desk", System: Linux, Sandbox: SandboxOn, AgentLimit: 6, OthersMay: OthersMay{AskRunner, AskThem},
			Permissions: Permissions{Allow, Allow, Allow, Allow, Allow, Allow, Ask, Ask}, AgentBrowser: DebuggerBrowser}
		if data, err = Write(hello, version); err != nil || strings.Contains(string(data), "agentBrowser") {
			t.Errorf("wrote %s, %v", data, err)
		}
		if _, err := ReadFromComputer(data, version); err != nil {
			t.Error(err)
		}
	}
}

// A CloudReady before Telling hears nothing about this computer, and changes nothing here.
func TestSpeaksWithOneBeforeTelling(t *testing.T) {
	const products = `{"type":"products","products":[{"id":"prod_a","name":"Shop","others":"everyone","people":2}]}`
	if m, err := ReadFromServer([]byte(products), AccountPolicy); err == nil {
		t.Errorf("read as %+v", m)
	}
	m, err := ReadFromServer([]byte(products), Sharing)
	if err != nil {
		t.Fatal(err)
	}
	if p := m.(Products).Products[0]; p.Work != Open || len(p.Users) != 0 {
		t.Errorf("got %+v", p)
	}
	back, err := Write(m, Sharing)
	if err != nil {
		t.Fatal(err)
	}
	same(t, []byte(products), back)

	// It keeps no starting prompt: it hears the one of this computer, and sends none with a start
	data, err := Write(Prompt{"Use the GPU."}, Sharing)
	if err != nil {
		t.Fatal(err)
	}
	same(t, []byte(`{"type":"prompt","prompt":"Use the GPU."}`), data)
	start := Start{Start: "start_a", Chat: "chat_a", Product: Product{"prod_a", "Shop"}, Key: strings.Repeat("a", 32), Lasts: 1, By: Person{"person_a", "Sam"}, Own: true,
		Prompt: "Use the GPU.", Browser: ForBrowser{Mode: BrowserRead}, Agent: ClaudeCode}
	for _, m := range []Message{Connected{Connection: "connection_a", Name: "desk", Runner: "person_a", PromptKept: true}, start} {
		data, err := Write(m, Sharing)
		if err != nil || strings.Contains(string(data), "prompt") || strings.Contains(string(data), "GPU") {
			t.Errorf("wrote %s, %v", data, err)
		}
		if read, err := ReadFromServer(data, AccountPolicy); err == nil {
			t.Errorf("read as %+v", read)
		}
		if data, err = Write(m, AccountPolicy); err != nil {
			t.Fatal(err)
		}
		if read, err := ReadFromServer(data, Sharing); err == nil {
			t.Errorf("read as %+v", read)
		}
	}
	if data, err := Write(Usage{}, Sharing); err == nil {
		t.Errorf("wrote %s", data)
	}
	for _, m := range []Message{Show{AgentLimit}, Prompt{}} {
		if data, err := Write(m, AccountPolicy); err == nil {
			t.Errorf("wrote %s", data)
		}
	}
}

// What a CloudReady before Sharing sends and gets has fewer fields. Each version takes only its own.
func TestSpeaksWithAnOlderCloudReady(t *testing.T) {
	const (
		connected = `{"type":"connected","connection":"connection_a"}`
		start     = `{"type":"start","start":"start_a","chat":"chat_a","name":"","product":{"id":"prod_a","name":"Shop"},"key":"3f9a1c7e5b2d4860af13c92e7b6d5048","lasts":1,"takes":""}`
	)
	for _, data := range []string{connected, start} {
		if m, err := ReadFromServer([]byte(data), AccountPolicy); err == nil {
			t.Errorf("read as %+v", m)
		}
		m, err := ReadFromServer([]byte(data), Waking)
		if err != nil {
			t.Error(err)
			continue
		}
		if s, ok := m.(Start); ok && !s.Own {
			t.Error("a start without a person isn't of the runner")
		}
		back, err := Write(m, Waking)
		if err != nil {
			t.Error(err)
		}
		same(t, []byte(data), back)
	}
	now := strings.Replace(start, `"takes":""`, `"takes":"","by":{"id":"person_a","name":"Nora Lindqvist"},"own":false,"prompt":"","browser":{"mode":"off","instructions":""},"agent":""`, 1)
	if _, err := ReadFromServer([]byte(now), AccountPolicy); err != nil {
		t.Error(err)
	}
	if m, err := ReadFromServer([]byte(now), Waking); err == nil {
		t.Errorf("read as %+v", m)
	}

	ask := AskPerson{Request: "request_a", Start: "start_a", Permission: AskedCommands, Exact: "make", Folder: "~/a", To: ToPerson, Logins: []string{"AWS"},
		Why: []Why{{Permission: AskedCommands, Found: []string{}}}}
	data, err := Write(ask, Waking)
	if err != nil {
		t.Fatal(err)
	}
	same(t, []byte(`{"type":"ask","request":"request_a","start":"start_a","permission":"commands","exact":"make","folder":"~/a"}`), data)
	ask.To = ToRunner
	for _, m := range []Message{ask, Answered{Request: "request_a", Allow: true}, ProductsHere{Products: []ToldProduct{}}, Prompt{}, Leave{Product: "prod_a"}, Migrate{Terminal: strings.Repeat("a5", 32)}} {
		if data, err := Write(m, Waking); err == nil {
			t.Errorf("wrote %s", data)
		}
	}
	data, err = Write(Agent{Start: "start_a", State: Failed, Reason: NotShared, Agent: ClaudeCode}, Waking)
	if err != nil || !strings.Contains(string(data), `"other"`) {
		t.Errorf("wrote %s, %v", data, err)
	}
	data, err = Write(Agent{Start: "start_a", State: CutOff, Agent: ClaudeCode}, Waking)
	if err != nil || !strings.Contains(string(data), `"stopped"`) {
		t.Errorf("wrote %s, %v", data, err)
	}
}
