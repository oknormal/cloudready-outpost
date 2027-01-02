package keep

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/paths"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// An agent asks for a login of this computer in the first line of a command, by its name:
//
//	# outpost-login: AWS
//	npx cdk deploy
//
// So it is one step for it, and the command starts right after the yes, with everything else that its shell tool can do. Without Outpost it is only a
// comment. The line is taken away: the rest is exactly what the person sees, and what runs.

const loginLine = "# outpost-login:"

var (
	firstLine = regexp.MustCompile(`^\s*#\s*outpost-login\s*:([^\n]*)(?:\n|$)`)
	anyLine   = regexp.MustCompile(`(?mi)^\s*#\s*outpost-logins?\b`)
)

// loginsFor takes the names of the logins off a command. There are none when it doesn't ask for any. `why` is for the agent, when that isn't clear.
func loginsFor(command string) (names []string, rest, why string) {
	m := firstLine.FindStringSubmatch(command)
	if m != nil {
		rest = command[len(m[0]):]
	}
	if anyLine.MatchString(rest) || m == nil && anyLine.MatchString(command) {
		return nil, "", "To ask for a login, the first line has to be such as \"" + loginLine + " AWS\", and the command comes below it, with several names in that one line."
	}
	if m == nil {
		return nil, command, ""
	}
	if rest = strings.TrimSpace(rest); rest == "" {
		return nil, "", "The command is missing. It comes in the lines below \"" + loginLine + "\"."
	}
	all := settings.LoginNames()
	for name := range strings.SplitSeq(m[1], ",") {
		name = strings.TrimSpace(name)
		i := slices.IndexFunc(all, func(one string) bool { return strings.EqualFold(one, name) })
		if i < 0 {
			return nil, "", "Outpost has no login with that name. Possible are: " + strings.Join(all, ", ") + ". Several go with commas between them. For Git, use the tools of " + Own + "."
		}
		if !slices.Contains(names, all[i]) {
			names = append(names, all[i])
		}
	}
	if len(names) > protocol.MaxLogins {
		return nil, "", fmt.Sprintf("These are too many logins for one command. At most %d go together, so split it.", protocol.MaxLogins)
	}
	return names, rest, ""
}

// withLogins asks whether one command may read logins of this computer, and has it run apart from everything else of the agent then. What the settings
// never allow was refused before.
func (a *Agent) withLogins(ctx context.Context, alone bool, names []string, command string, f commands.Found, reasons []protocol.Why) Verdict {
	called := strings.Join(names, " and ")
	switch {
	case alone:
		return No("A login is only for a command of Bash. Start it there, in the background when it takes long.")
	case a.Box == nil:
		return No("There is no sandbox here, so commands have the logins of the computer already. Run it without the line \"%s\".", loginLine)
	case !Internet(a.Job):
		return a.NotAllowed("the internet")
	}
	find := func() (all []string, err error) {
		for _, name := range names {
			paths, err := a.Keeper.Store.LoginsOf(a.Job.Settings, name)
			if errors.Is(err, settings.ErrNoLogin) {
				return nil, &missing{name}
			}
			if err != nil {
				return nil, err
			}
			all = append(all, paths...)
		}
		return all, nil
	}
	read, err := find()
	if v, ok := a.cantOpen(err); !ok {
		return v
	}
	if a.Host.May().Permissions.Deploy == protocol.Allow && !slices.ContainsFunc(read, func(p string) bool {
		return !slices.ContainsFunc(a.Job.Logins, func(has string) bool { return paths.Inside(has, p) })
	}) {
		return No("All your commands can read the login for %s already. Run it without the line \"%s\".", called, loginLine)
	}
	folder, who := a.Project.Now(), "The person"
	if a.Job.By != "" {
		who = runs
	}
	said, err := a.Host.AskLogins(ctx, names, command, folder, reasons...)
	switch {
	case errors.Is(err, agents.ErrLoginsClosed):
		return No("On this computer, an answer in the chat doesn't open logins, so nobody was asked. %s", insteadOf(a.Job, names[0]))
	case errors.Is(err, agents.ErrNotAllowed):
		return a.NotAllowed("open a login for a command")
	case errors.Is(err, agents.ErrCantAsk):
		return No("This CloudReady is too old to ask for a login, so nobody was asked. %s", insteadOf(a.Job, names[0]))
	}
	v := heard(who, said, err)
	if !v.Allow {
		return v
	}
	if !v.Logins {
		return No("%s allowed the command, but not the login: that is only opened by an answer on the computer itself, and not in CloudReady. So it didn't run. Say so in the chat.", who)
	}
	for of, now := range a.required(f, true) { // so can the permission, while it was asked
		if now == protocol.Never {
			return a.NotAllowed(label(of))
		}
	}
	// It can have gone or lead elsewhere since the question
	if read, err = find(); err != nil {
		v, _ := a.cantOpen(err)
		return v
	}
	text, err := a.Box.Lend(command, folder, read)
	if err != nil {
		a.Host.Log("The login for %s couldn't be opened for a command: %v", called, err)
		return No("The login for this couldn't be opened, so it didn't run. Why is in the log of Outpost on the computer. Say so.")
	}
	a.Host.Log("Opened the login for %s for this command only, in %s: %s", called, settings.Show(folder), command)
	return Verdict{Allow: true, Run: text}
}

type missing struct{ name string }

func (m *missing) Error() string { return "no login for " + m.name }

// cantOpen says why a login can't be opened. ok is that it can.
func (a *Agent) cantOpen(err error) (v Verdict, ok bool) {
	if err == nil {
		return Verdict{}, true
	}
	var none *missing
	if errors.As(err, &none) {
		return No("This computer has no login for %s, so nobody was asked. %s", none.name, insteadOf(a.Job, none.name)), false
	}
	a.Host.Log("A login that a command asked for stays closed: %v", err)
	return No("This login can't be opened here. Why is in the log of Outpost on the computer. Say so."), false
}

// insteadOf is what the agent does without the login.
func insteadOf(job agents.Job, name string) string {
	switch {
	case job.Helps != "":
		return "Say so in your answer, and that GitHub can deploy instead of this computer."
	case name == "AWS":
		return "Offer in the chat that GitHub deploys instead, with ask and one option \"Set that up\": it needs one press on a page of AWS, and no login on the computer. Then use connect_aws of cloudready. Don't have the person run a command for it, and never ask for a key."
	}
	return "Say so in the chat, and that GitHub can deploy instead of this computer. Never ask for a key."
}
