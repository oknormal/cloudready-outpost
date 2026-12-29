package settings

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Way is how Outpost talks to an agent.
type Way string

const (
	// WayOwn is one that Outpost has code for.
	WayOwn Way = "own"
	// WayACP is any that speaks the Agent Client Protocol.
	WayACP Way = "acp"
	// WayCodex is what Codex speaks, which is more than it can over WayACP.
	WayCodex Way = "codex"
	// WayReplies is any other command, which is started for each message and prints the answer.
	WayReplies Way = "replies"
)

// Message is how a program of WayReplies takes a message.
type Message string

const (
	// AsWord is as a word of its command: where AWord is in it, or as the last one.
	AsWord Message = "word"
	// OnInput is that it reads it.
	OnInput Message = "input"
)

// What the person can write in a command to say that. AWord can be a part of a word, and AnInput is the last one.
const (
	AWord   = "{message}"
	AnInput = "{input}"
)

// Kind is an agent that this computer has, and not one that runs for a chat. CloudReady hears about those that are on, but never the command, nor where the
// login is.
type Kind struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Way  Way    `json:"way"`
	// Command starts it: the full path of a program, and its arguments. It is never a line for a shell. Empty for WayOwn.
	Command []string `json:"command"`
	// Login are the files and folders below the home folder that it needs, as full paths. In the sandbox it can open these, and no others there.
	Login []string `json:"login"`
	On    bool     `json:"on"`
	// Others says that agents of others can be this one too.
	Others bool `json:"others"`
	// First is the one for new chats. One of those that are on is it.
	First bool `json:"first"`
	// Version and Can are what is known about it. Only a test writes that it can do something.
	Version string       `json:"version"`
	Can     protocol.Can `json:"can"`
	// Tested is nil until then.
	Tested *Tested `json:"tested,omitempty"`
	// Websites are those that the agent itself needs, next to those that Outpost knows of, and that the person allowed for it. They count with "Only these websites".
	Websites []string `json:"websites,omitempty"`
	// Message is only for WayReplies, and what a test found. See Takes.
	Message Message `json:"message,omitempty"`
}

// Takes is how it gets a message, or empty when nobody knows yet. What the command says counts first.
func (k Kind) Takes() Message {
	switch {
	case slices.ContainsFunc(k.Command, func(word string) bool { return strings.Contains(word, AWord) }):
		return AsWord
	case len(k.Command) > 0 && k.Command[len(k.Command)-1] == AnInput:
		return OnInput
	}
	return k.Message
}

// With is its command with this message, and what it reads. That is nil when it reads nothing.
func (k Kind) With(message string) (argv []string, input *string) {
	if k.Takes() == OnInput {
		if argv = slices.Clone(k.Command); argv[len(argv)-1] == AnInput {
			argv = argv[:len(argv)-1]
		}
		return argv, &message
	}
	found := false
	for _, word := range k.Command {
		found = found || strings.Contains(word, AWord)
		argv = append(argv, strings.ReplaceAll(word, AWord, message))
	}
	if !found {
		argv = append(argv, message)
	}
	return argv, nil
}

// Tested is how it was when it was tested. When something of that is different, the test says nothing about it any more.
type Tested struct {
	// Program is where the program was, without links, and Print tells that file from another one in the same place.
	Program string           `json:"program"`
	Print   string           `json:"print"`
	Sandbox protocol.Sandbox `json:"sandbox"`
}

// Untried is what is known about one that nobody tested.
func Untried() protocol.Can {
	return protocol.Can{Tools: protocol.Untried, Asks: protocol.Untried, Resume: protocol.Untried, Steer: protocol.Untried, Limit: protocol.Untried}
}

// claudeCode is always in the list. It was the only one before there was a list.
func claudeCode() Kind {
	return Kind{ID: protocol.ClaudeCode, Name: "Claude Code", Way: WayOwn, Command: []string{}, Login: []string{}, On: true, Others: true,
		Can: protocol.Can{Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Does, Limit: protocol.Does}}
}

func (s Store) kinds() string { return s.path("agents.json") }

// kept is the file. It isn't in the settings, because an older Outpost refuses those when it doesn't know something in them.
type kept struct {
	Version int    `json:"version"`
	Agents  []Kind `json:"agents"`
	// Offered are those that the person was told of because they are installed. It comes only once.
	Offered []string `json:"offered,omitempty"`
}

// Kinds are the agents that this computer has. When the file is broken, that is an error, and none of them starts: it can allow less than what counts without it.
func (s Store) Kinds() ([]Kind, error) {
	in, err := s.kept()
	return in.Agents, err
}

func (s Store) kept() (in kept, err error) {
	data, err := private.Read(s.kinds(), largest)
	if errors.Is(err, fs.ErrNotExist) {
		return kept{Agents: tidied(nil)}, nil
	}
	if err != nil {
		return in, err
	}
	if err = json.Unmarshal(data, &in, json.RejectUnknownMembers(true)); err == nil && in.Version != 1 {
		err = fmt.Errorf("it is of version %d", in.Version)
	}
	in.Agents = tidied(in.Agents)
	if err == nil {
		err = checkKinds(in.Agents)
	}
	if err != nil {
		return kept{}, fmt.Errorf("the list of agents in %s is broken: %w", s.kinds(), err)
	}
	return in, nil
}

// ChangeKinds changes the list, while no other command can.
func (s Store) ChangeKinds(change func([]Kind) ([]Kind, error)) ([]Kind, error) {
	in, err := s.changeKept(func(in *kept) (err error) {
		in.Agents, err = change(in.Agents)
		return err
	})
	return in.Agents, err
}

// Offer gives those of these agents that the person wasn't told of yet, and remembers them.
func (s Store) Offer(ids []string) (fresh []string, err error) {
	is := func(in kept) (list []string) {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return slices.Contains(in.Offered, id) })
	}
	in, err := s.kept()
	if err != nil || len(is(in)) == 0 {
		return nil, err
	}
	_, err = s.changeKept(func(in *kept) error {
		fresh = is(*in)
		in.Offered = append(in.Offered, fresh...)
		return nil
	})
	return fresh, err
}

func (s Store) changeKept(change func(*kept) error) (kept, error) {
	if err := private.Folder(s.Folder); err != nil {
		return kept{}, err
	}
	unlock, err := private.Lock(s.lock())
	if err != nil {
		return kept{}, err
	}
	defer unlock()
	in, err := s.kept()
	if err == nil {
		err = change(&in)
	}
	if err != nil {
		return kept{}, err
	}
	in.Version, in.Agents = 1, tidied(in.Agents)
	if err := checkKinds(in.Agents); err != nil {
		return kept{}, err
	}
	data, err := json.Marshal(in, jsontext.WithIndent("  "))
	if err != nil {
		return kept{}, err
	}
	return in, private.Write(s.kinds(), append(data, '\n'))
}

// tidied has Claude Code in it, and one of those that are on is the first.
func tidied(all []Kind) []Kind {
	all = slices.Clone(all)
	if !slices.ContainsFunc(all, func(k Kind) bool { return k.ID == protocol.ClaudeCode }) {
		all = append([]Kind{claudeCode()}, all...)
	}
	for i := range all {
		all[i].First = all[i].First && all[i].On
	}
	if !slices.ContainsFunc(all, func(k Kind) bool { return k.First }) {
		if i := slices.IndexFunc(all, func(k Kind) bool { return k.On }); i >= 0 {
			all[i].First = true
		}
	}
	return all
}

func checkKinds(all []Kind) error {
	var on []protocol.Kind
	names := map[string]bool{}
	for _, k := range all {
		name := strings.ToLower(k.Name)
		if names[name] {
			return fmt.Errorf("there are two agents with the name %q", k.Name)
		}
		names[name] = true
		on = append(on, k.Told(protocol.Ready))
		switch {
		case (k.ID == protocol.ClaudeCode) != (k.Way == WayOwn):
			return fmt.Errorf("%s can't have the way %q", k.Name, k.Way)
		case k.Way == WayOwn:
		case !slices.Contains([]Way{WayACP, WayCodex, WayReplies}, k.Way):
			return fmt.Errorf("%s has the way %q, which isn't known", k.Name, k.Way)
		case len(k.Command) == 0 || !filepath.IsAbs(k.Command[0]):
			return fmt.Errorf("%s has no program with a full path", k.Name)
		}
		if slices.ContainsFunc(k.Login, func(path string) bool { return !filepath.IsAbs(path) }) {
			return fmt.Errorf("%s has a login without a full path", k.Name)
		}
	}
	_, err := protocol.Write(protocol.Kinds{Kinds: on}, protocol.Version)
	return err
}

// Told is what CloudReady hears about it.
func (k Kind) Told(state protocol.KindState) protocol.Kind {
	return protocol.Kind{ID: k.ID, Name: k.Name, Version: k.Version, State: state, Can: k.Can, Others: k.Others, First: k.First}
}

// KindOf finds one by its id. An empty id is the first.
func KindOf(all []Kind, id string) *Kind {
	i := slices.IndexFunc(all, func(k Kind) bool { return k.ID == id || id == "" && k.First })
	if i < 0 {
		return nil
	}
	return &all[i]
}

// What ChangeKind can do.
const (
	TurnOn    = "on"
	TurnOff   = "off"
	Remove    = "remove"
	MakeFirst = "first"
	ForOthers = "others"
	ForMe     = "me"
)

// ChangeKind changes one of the list, by its id or its name, and gives it as it was. Its program, its login and its settings stay as they are, also when it is removed.
func ChangeKind(all *[]Kind, name, what string) (was Kind, err error) {
	i := slices.IndexFunc(*all, func(k Kind) bool { return k.ID == name || strings.EqualFold(k.Name, name) })
	if i < 0 {
		return was, fmt.Errorf("there is no agent %q. \"outpost agents\" lists them", name)
	}
	k := &(*all)[i]
	was = *k
	switch what {
	case TurnOn, TurnOff:
		k.On = what == TurnOn
	case ForOthers, ForMe:
		k.Others = what == ForOthers
	case MakeFirst:
		if !k.On {
			return was, fmt.Errorf("%s is off, so it can't start new chats", k.Name)
		}
		for n := range *all {
			(*all)[n].First = n == i
		}
	case Remove:
		if k.Way == WayOwn {
			return was, fmt.Errorf("%s is known to Outpost, so it can only be turned off: outpost agents off %s", k.Name, k.ID)
		}
		*all = slices.Delete(*all, i, i+1)
	default:
		return was, fmt.Errorf("an agent can't be changed with %q", what)
	}
	return was, nil
}

// NewKind makes one of what the person typed. `name` is what people read, and its id comes from that. The command is a list of words: the first is a program,
// by its name or its path. Nothing of it is run. `folder` is where relative paths start.
func (s Store) NewKind(name string, way Way, command []string, login, folder string) (k Kind, err error) {
	k = Kind{ID: idFor(name), Name: strings.TrimSpace(name), Way: way, Login: []string{}, On: true, Can: Untried()}
	if k.ID == "" {
		return k, fmt.Errorf("%q can't be the name of an agent. It needs a letter from a to z or a digit", name)
	}
	if len(command) == 0 || command[0] == "" {
		return k, errors.New("the command is missing")
	}
	program, err := Program(command[0], folder)
	if err != nil {
		return k, err
	}
	k.Command = append([]string{program}, command[1:]...)
	if at := slices.Index(command, AnInput); at >= 0 && at < len(command)-1 || at == 0 {
		return k, fmt.Errorf("%s has to be the last word of the command", AnInput)
	}
	word := slices.ContainsFunc(k.Command[1:], func(word string) bool { return strings.Contains(word, AWord) })
	if word && k.Command[len(k.Command)-1] == AnInput {
		return k, fmt.Errorf("the command has %s and %s in it, and a message only goes to one of them", AWord, AnInput)
	}
	if at := isCode(k.Command); at >= 0 {
		return k, fmt.Errorf("%q would run what a message says, because %s is in the text of a script. Give it to the script as an argument, or on its input with %s", filepath.Base(k.Command[at]), AWord, AnInput)
	}
	if word || k.Command[len(k.Command)-1] == AnInput {
		k.Way = WayReplies
	}
	if login != "" {
		path, err := s.LoginFolder(Typed(folder, login))
		if err != nil {
			return k, err
		}
		k.Login = []string{path}
	}
	return k, checkKinds(tidied([]Kind{k}))
}

// runsText are programs that take a script as a word of their command, after one of the flags. allText are those where that is all that comes then.
var (
	runsText = regexp.MustCompile(`(?i)^(?:(?:ba|z|da|k|fi|a|c|tc|nu)?sh|busybox|su|python[\d.]*|pypy[\d.]*|node|nodejs|bun|deno|perl[\d.]*|ruby[\d.]*|php[\d.]*|lua[\d.]*|osascript|[gmn]?awk|g?sed|xonsh|rscript|elixir|julia)$`)
	allText  = regexp.MustCompile(`(?i)^(?:cmd|pwsh|powershell|ssh)$`)
	asText   = regexp.MustCompile(`(?i)^(?:-[a-z]*[cepr]|--(?:eval|print|command|exec|execute|run)|eval)$`)
	toShell  = regexp.MustCompile(`(?i)^(?:-c|-com[a-z]*|-e|-ec|-en[a-z]*|/[ckr])$`)
	inText   = regexp.MustCompile(`(?i)^(?:-[a-z]*[cepr]|--(?:eval|print|command|exec|execute|run)=|/[ckr])[^=]*\{message\}`)
)

// isCode says which program would take a message for a script, or -1. The words of anybody in the chat would be commands then.
func isCode(command []string) int {
	for i, program := range command {
		name := strings.TrimSuffix(strings.ToLower(filepath.Base(program)), ".exe")
		all := allText.MatchString(name)
		if !all && !runsText.MatchString(name) {
			continue
		}
		before := ""
		for n, word := range command[i+1:] {
			flag := strings.HasPrefix(word, "-") || all && strings.HasPrefix(word, "/")
			switch {
			case strings.Contains(word, AWord):
				if !all && asText.MatchString(before) || inText.MatchString(word) || n == 0 && strings.HasSuffix(name, "awk") || name == "ssh" || name == "powershell" {
					return i
				}
			case all && toShell.MatchString(word) && strings.Contains(strings.Join(command[i+1+n:], " "), AWord):
				return i
			}
			// What comes after a script is for that
			if script := !flag && word != "eval" && (before == "" || before == "-m" || strings.ContainsAny(word, `./\`)); script && !asText.MatchString(before) && name != "ssh" && name != "powershell" || strings.EqualFold(word, "-file") {
				break
			}
			before = word
		}
	}
	return -1
}

// idFor makes an id of a name, such as "my-quill" of "My Quill".
func idFor(name string) string {
	id := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(name))
	id = strings.Join(strings.FieldsFunc(id, func(r rune) bool { return r == '-' }), "-")
	return strings.Trim(id[:min(len(id), 40)], "-")
}

// Program gives the full path of a program that the person named. A link stays one: an update of the program often only changes where that leads.
func Program(name, folder string) (string, error) {
	path := name
	if strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, "~") {
		path = Typed(folder, name)
	} else if found, err := exec.LookPath(name); err != nil {
		return "", fmt.Errorf("there is no program %q on this computer", name)
	} else {
		path = found
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("%s isn't a program", Show(path))
	}
	return filepath.Abs(path)
}

// LoginFolder gives the full path of the folder with the login of an agent. The agent can change all that is in it, so it can't have more in it than that: it is in
// the home folder and not all of that, it is no link, and neither the settings of Outpost nor the login of anything else that Outpost knows is there.
func (s Store) LoginFolder(path string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	now, err := s.Load()
	if err != nil && !errors.Is(err, ErrNone) {
		return "", err
	}
	full, err := s.login(path, now.Folders())
	if err != nil {
		return "", err
	}
	real := resolved(home)
	if info, err := os.Stat(full); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", Show(full))
	}
	if !inside(real, full) || full == real {
		return "", fmt.Errorf("%s isn't in your home folder", Show(full))
	}
	// Where the agent looks for it has to be where it is. A link would lead to nothing in the sandbox
	if abs, err := filepath.Abs(path); err != nil {
		return "", err
	} else if rel, err := filepath.Rel(home, abs); err != nil || filepath.Join(real, rel) != full {
		return "", fmt.Errorf("%s is a link, or in one. The agent wouldn't find it in the sandbox", Show(abs))
	}
	for _, place := range otherLogins() {
		if at := filepath.Join(real, filepath.FromSlash(place)); inside(full, at) || inside(at, full) {
			return "", fmt.Errorf("%s has another login in it, or is one: %s. Choose the folder of this agent alone", Show(full), Show(at))
		}
	}
	return full, nil
}

// otherLogins are the places below the home folder that an added agent never gets.
func otherLogins() (places []string) {
	for _, place := range loginPlaces {
		places = append(places, place.Path)
	}
	return append(append(places, gitLogins...), ".gnupg", ".password-store", ".local/share/keyrings", ".mozilla", ".config/google-chrome", ".config/chromium",
		"Library/Keychains", ".claude", ".claude.json", ".bashrc", ".profile", ".zshrc")
}
