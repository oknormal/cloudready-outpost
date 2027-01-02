package remote

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The person can have settings of git for some projects only, such as the key for work in [includeIf "gitdir:~/work/"]. git runs in a repository of Outpost here,
// where these don't count by themselves. So they are given to it when it goes to a remote. What is set in the repository itself never counts: an agent can have
// written that.

type setting struct{ key, value string }

type settingsOf struct{} // the settings in a context

// inside gives a context in which git goes to remotes as it does in this repository of the person, with this remote.
func (r *Remotes) inside(ctx context.Context, f *repository, address string) context.Context {
	// For [includeIf "hasconfig:remote.*.url:..."]
	return context.WithValue(ctx, settingsOf{}, append([]setting{{"remote.outpost.url", address}}, r.only(ctx, f)...))
}

// same gives a context the settings of another one.
func same(ctx, as context.Context) context.Context {
	return context.WithValue(ctx, settingsOf{}, as.Value(settingsOf{}))
}

// lacking is what the remote is called for a clone that was made without some files.
const lacking = "there"

type lazily struct{}

// lacks gives a context in which git gets what such a clone doesn't have from its remote, when it needs that: files that a change is written against, and old
// ones that come back. Only this address is asked, whatever the settings of the clone say. For other clones it changes nothing.
func lacks(ctx context.Context, f *repository, address string) context.Context {
	if !f.partial {
		return ctx
	}
	all, _ := ctx.Value(settingsOf{}).([]setting)
	remote := "remote." + lacking + "."
	all = append(slices.Clip(all), setting{remote + "url", address}, setting{remote + "promisor", "true"},
		// All that is new comes at once. With any filter at all, git knows that what is missing after that is no mistake
		setting{remote + "partialCloneFilter", "blob:limit=1g"},
		// Otherwise a push sends the whole history when others pushed since, and gets all files of it first
		setting{"push.negotiate", "true"})
	return context.WithValue(context.WithValue(ctx, settingsOf{}, all), lazily{}, true)
}

// forRemotes are the settings of a context, as git takes them from its environment. The command line would end the name of one at the first =.
func forRemotes(ctx context.Context) []string {
	all, _ := ctx.Value(settingsOf{}).([]setting)
	env := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(all))}
	for i, s := range all {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, s.key), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, s.value))
	}
	return env
}

// only are the settings of the person that count in this repository, and not everywhere.
func (r *Remotes) only(ctx context.Context, f *repository) (all []setting) {
	ctx, done := context.WithTimeout(ctx, longest)
	defer done()
	list := []string{"config", "--global", "--includes", "--show-origin", "--null", "--list"}
	everywhere, err := r.git(ctx, "", list...)
	if err != nil {
		return nil // the person has none
	}
	here, err := r.git(ctx, f.git, list...)
	if err != nil || here == everywhere {
		return nil
	}
	usual, later := strings.Split(everywhere, "\x00"), map[string]bool{}
	entries := strings.Split(here, "\x00")
	// From the end, because what comes later in the files of the person counts more
	for i := len(entries)/2*2 - 2; i >= 0; i -= 2 {
		file := strings.TrimPrefix(entries[i], "file:")
		key, value, has := strings.Cut(entries[i+1], "\n")
		if last := len(usual)/2*2 - 2; last >= 0 && usual[last] == entries[i] && usual[last+1] == entries[i+1] {
			usual = usual[:last]
			later[key] = true
			continue
		}
		several := strings.HasSuffix(key, ".helper") || strings.HasSuffix(key, "insteadof") || strings.HasSuffix(key, ".extraheader")
		if !forRemote(key) || later[key] && !several || r.ofAgents(file, f) {
			continue
		}
		if !has {
			value = "true"
		}
		all = append(all, setting{key, value})
	}
	slices.Reverse(all)
	return all
}

func forRemote(key string) bool {
	return key == "core.sshcommand" || slices.ContainsFunc([]string{"ssh.", "url.", "credential.", "http."}, func(p string) bool { return strings.HasPrefix(key, p) })
}

// ofAgents says whether a file with settings is one that an agent can write. They can name programs.
func (r *Remotes) ofAgents(file string, f *repository) bool {
	real, err := filepath.EvalSymlinks(file)
	if err != nil || !filepath.IsAbs(real) {
		return true
	}
	if is, err := os.Stat(real); err != nil || !is.Mode().IsRegular() {
		return true
	}
	return slices.ContainsFunc([]string{r.found.Folder, f.path, f.git}, func(folder string) bool { return within(real, folder) })
}
