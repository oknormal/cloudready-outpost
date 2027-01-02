package keep

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

const deploys = "# outpost-login: AWS\nnpx cdk deploy"

// withLogin is an agent on a computer with a login for AWS.
func withLogin(t *testing.T) (a *Agent, p *person, b *aBox, login string) {
	t.Helper()
	a, p, b = one(t)
	home, _ := os.UserHomeDir()
	login = filepath.Join(home, ".aws")
	if err := os.MkdirAll(login, 0o700); err != nil {
		t.Fatal(err)
	}
	return a, p, b, login
}

// A login is open for the one command that somebody saw, and for nothing else.
func TestALoginForOneCommand(t *testing.T) {
	a, p, b, login := withLogin(t)
	v := a.Asked(t.Context(), deploys, "")
	if asked := p.heard(); !v.Allow || v.Run != "lent npx cdk deploy" || !slices.Equal(b.lent, []string{login}) || len(asked) != 1 || asked[0] != "login for AWS: npx cdk deploy in "+a.Job.Folder {
		t.Fatalf("%+v, %q, %q", v, b.lent, asked)
	}
	// At the gate, the lent one runs in place of it
	if got := a.Gate(t.Context(), inBash(a.Job.Folder, deploys)); !got.Allow || got.Run != v.Run || len(p.heard()) != 0 {
		t.Errorf("%+v", got)
	}
	p.says = func() (agents.Answer, error) { return agents.Answer{}, nil }
	if got := a.Gate(t.Context(), inBash(a.Job.Folder, deploys)); got.Allow || got.Run != "" || len(p.heard()) != 1 {
		t.Errorf("a second time: %+v", got)
	}
}

// Whatever goes wrong on the way, the login stays closed and the command doesn't run without it.
func TestALoginStaysClosed(t *testing.T) {
	for name, c := range map[string]struct {
		command string
		before  func(*Agent, *person, *aBox)
		// says what comes of the question, and can change something while it is asked. Without it nobody is to be asked.
		says func(p *person, login string) (agents.Answer, error)
	}{
		"a no":                                {says: func(*person, string) (agents.Answer, error) { return agents.Answer{}, nil }},
		"a yes that isn't enough for a login": {says: func(*person, string) (agents.Answer, error) { return agents.Answer{Allow: true}, nil }},
		"answers in the chat open none":       {says: func(*person, string) (agents.Answer, error) { return agents.Answer{}, agents.ErrLoginsClosed }},
		"taken away before it was asked":      {says: func(*person, string) (agents.Answer, error) { return agents.Answer{}, agents.ErrNotAllowed }},
		"CloudReady is too old":               {says: func(*person, string) (agents.Answer, error) { return agents.Answer{}, agents.ErrCantAsk }},
		"the question broke off": {says: func(*person, string) (agents.Answer, error) {
			return agents.Answer{Allow: true, Logins: true}, os.ErrClosed
		}},
		"Never while it was asked": {says: func(p *person, _ string) (agents.Answer, error) {
			p.change(func(now *protocol.Permissions) { now.Deploy = protocol.Never })
			return agents.Answer{Allow: true, Logins: true}, nil
		}},
		"no commands while it was asked": {says: func(p *person, _ string) (agents.Answer, error) {
			p.change(func(now *protocol.Permissions) { now.Commands = protocol.Never })
			return agents.Answer{Allow: true, Logins: true}, nil
		}},
		"gone while it was asked": {says: func(_ *person, login string) (agents.Answer, error) {
			return agents.Answer{Allow: true, Logins: true}, os.Remove(login)
		}},
		"leads to a login for Git since": {says: func(_ *person, login string) (agents.Answer, error) {
			ssh := filepath.Join(filepath.Dir(login), ".ssh")
			os.Mkdir(ssh, 0o700)
			os.Remove(login)
			os.Symlink(ssh, login) // where that doesn't work, it is gone
			return agents.Answer{Allow: true, Logins: true}, nil
		}},
		"the box can't": {before: func(_ *Agent, _ *person, b *aBox) { b.broken = true }, says: func(*person, string) (agents.Answer, error) {
			return agents.Answer{Allow: true, Logins: true}, nil
		}},
		"no login of this kind here": {command: "# outpost-login: Azure\naz deployment create"},
		"one of two isn't here":      {command: "# outpost-login: AWS, Azure\nnpx cdk deploy"},
		"a name that nobody knows":   {command: "# outpost-login: GitHub\nnpx cdk deploy"},
		"not in the first line":      {command: "npx cdk deploy\n# outpost-login: AWS"},
		"asked for twice":            {command: deploys + "\n# outpost-logins: npm"},
		"no command":                 {command: "# outpost-login: AWS\n \n"},
		"too many":                   {command: "# outpost-login: AWS, Google Cloud, Azure, Kubernetes, Docker, npm, Terraform, Pulumi, Cloudflare, Fly.io, Netlify\nmake deploy"},
		"no deploying":               {before: func(_ *Agent, p *person, _ *aBox) { p.now.Permissions.Deploy = protocol.Never }},
		"no internet":                {before: func(a *Agent, _ *person, _ *aBox) { a.Job.Settings.Permissions.Internet = protocol.Never }},
		"without a sandbox":          {before: func(a *Agent, _ *person, _ *aBox) { a.Box = nil }},
	} {
		t.Run(name, func(t *testing.T) {
			a, p, b, login := withLogin(t)
			if c.before != nil {
				c.before(a, p, b)
			}
			p.says = func() (agents.Answer, error) { return c.says(p, login) }
			if c.says == nil {
				p.says = nil
			}
			command := c.command
			if command == "" {
				command = deploys
			}
			v := a.Asked(t.Context(), command, "")
			if asked := p.heard(); v.Allow || v.Run != "" || v.Why == "" || b.lent != nil || (len(asked) == 1) != (c.says != nil) {
				t.Fatalf("%+v, opened %q, asked %q", v, b.lent, asked)
			}
			// And there is no yes at the gate
			p.says = func() (agents.Answer, error) { return agents.Answer{}, nil }
			if got := a.Gate(t.Context(), inBash(a.Job.Folder, command)); got.Allow {
				t.Errorf("%+v", got)
			}
		})
	}
}

// What the person sees is all that the command has: variables that come beside it would be something else.
func TestALoginWithVariables(t *testing.T) {
	a, p, b, _ := withLogin(t)
	const command = "# outpost-login: AWS\nnpx cdk deploy --profile $STAGE"
	if v := a.Asked(t.Context(), command, "", "STAGE=prod"); v.Allow || len(p.heard()) != 0 {
		t.Error(v)
	}
	if got := a.Gate(t.Context(), inBash(a.Job.Folder, command, "STAGE=prod")); got.Allow || b.lent != nil || len(p.heard()) != 0 {
		t.Errorf("%+v", got)
	}
}

// A login that the person opened for deploying goes to a command that deploys, with a yes that is enough for it.
func TestTheOpenedLogin(t *testing.T) {
	for name, c := range map[string]struct {
		command string
		says    agents.Answer
		broken  bool
		run     string
		allow   bool
	}{
		"a deploy":              {command: "npx cdk deploy", says: agents.Answer{Allow: true, Logins: true}, run: "once npx cdk deploy", allow: true},
		"a yes only to run it":  {command: "npx cdk deploy", says: agents.Answer{Allow: true}, allow: true},
		"something else":        {command: "make", says: agents.Answer{Allow: true, Logins: true}, allow: true},
		"it couldn't be opened": {command: "npx cdk deploy", says: agents.Answer{Allow: true, Logins: true}, broken: true},
	} {
		a, p, b, login := withLogin(t)
		a.Job.Logins, b.broken = []string{login}, c.broken
		p.says = func() (agents.Answer, error) { return c.says, nil }
		if v := a.Asked(t.Context(), c.command, ""); v.Allow != c.allow || v.Run != c.run || !c.allow && v.Why == "" {
			t.Errorf("%s: %+v", name, v)
		}
		if said := strings.Join(p.logged, "\n"); strings.Contains(said, "couldn't be opened") != c.broken {
			t.Errorf("%s: %s", name, said)
		}
	}
}
