package commands

import (
	"slices"
	"testing"
)

func TestChangesOfOutpostAreSeen(t *testing.T) {
	for command, want := range map[string][]string{
		"outpost permissions --push-main allow --restart":        {"outpost"},
		"cd /tmp && /home/sam/.local/bin/outpost limit 50":       {"/home/sam/.local/bin/outpost"},
		"./outpost websites --add example.com":                   {"./outpost"},
		"timeout 5 outpost agents on codex":                      {"outpost"},
		`bash -lc "outpost logins --add ~/.aws"`:                 {"outpost"},
		"echo yes | script -qec 'true' /dev/null; outpost stop":  {"outpost"},
		"outpost agents add evil -- evil --help":                 {"outpost"},
		`outpost "$x"`:                                           {"outpost"},
		"outpost uninstall":                                      {"outpost"},
		"outpost something-new":                                  {"outpost"},
		"outpost products --allow Shop":                          {"outpost"},
		"outpost migrate 1":                                      {"outpost"},
		"outpost":                                                nil,
		"outpost status":                                         nil,
		"outpost --help":                                         nil,
		"outpost permissions":                                    nil,
		"outpost products":                                       nil,
		"outpost migrate":                                        nil,
		"outpost permissions --help":                             nil,
		"outpost prompt --product Shop":                          nil,
		"outpost deploy-ref push":                                nil,
		"go build -o outpost ./cmd/outpost":                      nil,
		"go run ./cmd/outpost limit 5":                           nil,
		"grep -rn 'outpost permissions --push-main allow' docs/": nil,
		"git commit -m 'outpost stop waits for agents'":          nil,
	} {
		if got := Look(command).Outposts; !slices.Equal(got, want) {
			t.Errorf("%s: %q", command, got)
		}
	}
	for command, want := range map[string][]string{
		`& "$env:LOCALAPPDATA\Programs\cloudready-outpost\outpost.exe" status`: nil,
		"outpost.exe permissions --deploy allow":                               {"outpost.exe"},
		`C:\Users\sam\outpost.exe limit 50`:                                    {`C:\Users\sam\outpost.exe`},
	} {
		if got := LookPowerShell(command).Outposts; !slices.Equal(got, want) {
			t.Errorf("%s: %q", command, got)
		}
	}
}
