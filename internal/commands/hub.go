package commands

import (
	"regexp"
	"slices"
	"strings"
)

// ofHub are options of gh before and behind its commands that have a value. The others of each command don't matter here.
var ofHub = []string{"-R", "--repo", "--hostname"}

// What changes something on GitHub, by the command of gh. Others with a name like these only read.
var (
	releases = []string{"create", "new", "upload", "edit", "delete", "delete-asset"}
	method   = regexp.MustCompile(`^(-X|--method)`)
	// Parts of addresses of its API
	merges    = regexp.MustCompile(`/((pulls|merge_requests)/[^/]+/merge|merges)$`)
	requests  = regexp.MustCompile(`/(pulls|merge_requests)$`)
	onRemote  = regexp.MustCompile(`/(git/refs(/.*)?|contents/.*|branches/[^/]+/rename|merge-upstream)$`)
	goingLive = regexp.MustCompile(`/(dispatches|releases(/.*)?|deployments(/.*)?|pages(/.*)?)$`)
	// and what its queries do
	mutations = regexp.MustCompile(`\b(mergePullRequest|enablePullRequestAutoMerge|enqueuePullRequest|mergeBranch|createPullRequest|createCommitOnBranch|updateRefs?|createRef|deleteRef|createDeployment|createRelease)\b`)
)

// hub says what a command of gh, the program of GitHub, does, or one of glab, which has the same ones for GitLab.
func hub(name string, args []string, depth int) (f Found) {
	if depth > deepest {
		return Found{Other: true}
	}
	f.Other = true
	defer func() { f.Other = !f.PullRequest && !f.Merge || f.Deploy }()
	var words []string
	for i := 0; i < len(args); i++ {
		if slices.Contains(ofHub, args[i]) {
			i++
		} else if !strings.HasPrefix(args[i], "-") {
			words = append(words, args[i])
		}
	}
	if len(words) == 0 {
		return f
	}
	if words[0] == "api" {
		f.calls(name, args[slices.Index(args, "api")+1:])
		return f
	}
	if len(words) < 2 {
		f.hidden = hazy(words[0])
		return f
	}
	switch what, does := words[0], words[1]; {
	case hazy(what + does):
		f.hidden = true
	case (what == "pr" || what == "mr") && (does == "create" || does == "new"):
		f.PullRequest = true
	case (what == "pr" || what == "mr") && (does == "merge" || does == "accept"):
		f.Merge = true
	case what == "alias" && does == "set" && len(words) > 3:
		if command, ok := strings.CutPrefix(words[3], "!"); ok {
			return text(command, depth+1)
		}
		return hub(name, strings.Fields(words[3]), depth+1)
	case what == "repo" && does == "sync", what == "repo" && (does == "create" || does == "new") && has(args, "--push"):
		f.Push = true
	case what == "release" && slices.Contains(releases, does), what == "workflow" && does == "run":
		f.deploying(name, does)
	}
	return f
}

// calls adds what a call of the API does. Without a method, one with fields is a POST.
func (f *Found) calls(program string, args []string) {
	how, address, query := "", "", ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() string {
			if i++; i < len(args) {
				return args[i]
			}
			return ""
		}
		switch {
		case a == "-X" || a == "--method":
			how = next()
		case method.MatchString(a):
			how = strings.TrimLeft(method.ReplaceAllString(a, ""), "=")
		case slices.Contains([]string{"-f", "-F", "--field", "--raw-field", "--input"}, a):
			query += "\n" + next()
		case strings.HasPrefix(a, "-f") || strings.HasPrefix(a, "-F") || strings.HasPrefix(a, "--field=") || strings.HasPrefix(a, "--raw-field=") || strings.HasPrefix(a, "--input="):
			query += "\n" + a
		case slices.Contains([]string{"-H", "--header", "-q", "--jq", "-t", "--template", "-p", "--preview", "--cache", "--hostname"}, a):
			next()
		case !strings.HasPrefix(a, "-") && address == "":
			address = a
		}
	}
	if how == "" && query != "" {
		how = "POST"
	}
	how = strings.ToUpper(how)
	if how == "" || how == "GET" || how == "HEAD" {
		return
	}
	address, _, _ = strings.Cut(address, "?")
	address = "/" + strings.Trim(address, "/")
	switch {
	case address == "/graphql":
		for _, name := range mutations.FindAllString(query, -1) {
			switch {
			case strings.Contains(strings.ToLower(name), "merge"), name == "enqueuePullRequest":
				f.Merge = true
			case name == "createPullRequest":
				f.PullRequest = true
			case name == "createDeployment" || name == "createRelease":
				f.deploying(program, name)
			default:
				f.Push = true
			}
		}
		f.hidden = f.hidden || hazy(query) && strings.Contains(query, "query=")
	case merges.MatchString(address), address == "/"+unknown:
		f.Merge = true
	case requests.MatchString(address):
		f.PullRequest = true
	case onRemote.MatchString(address):
		f.Push = true
	case goingLive.MatchString(address):
		f.deploying(program, address[strings.LastIndex(address, "/")+1:])
	}
}
