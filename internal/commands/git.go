package commands

import (
	"maps"
	"slices"
	"strings"
)

// Options of git that do no more than their command is there for. "x:" has a value, which can be the next word, "x?" can have one in the same word, and that of "x!"
// is a command that git runs. "x$" is for other programs: its value and all behind it are the words.
const (
	comparing = `a b c m p q r s t u w z D R W B? C? M? U? X? G: I: O: S: l: abbrev? anchored: base binary break-rewrites? cached cc check color? color-moved?
		color-moved-ws: color-words? combined-all-paths compact-summary cumulative default-prefix diff-algorithm: diff-filter: dirstat? dirstat-by-file? dst-prefix: exit-code
		find-copies? find-copies-harder find-object: find-renames? follow full-index function-context histogram ignore-all-space ignore-blank-lines ignore-cr-at-eol
		ignore-matching-lines: ignore-space-at-eol ignore-space-change ignore-submodules? indent-heuristic inter-hunk-context: irreversible-delete ita-invisible-in-index
		ita-visible-in-index line-prefix: merge-base minimal name-only name-status no-commit-id no-ext-diff no-index no-prefix no-renames no-textconv numstat ours output-indicator-context:
		output-indicator-new: output-indicator-old: patch patch-with-raw patch-with-stat patience pickaxe-all pickaxe-regex quiet raw relative? rename-empty rotate-to: shortstat
		skip-to: src-prefix: staged stat? stat-count: stat-graph-width: stat-name-width: stat-width: submodule? summary text theirs unified? word-diff? word-diff-regex:
		ws-error-highlight:`
	history = `E F P g i n: L: abbrev-commit after: all all-match alternate-refs ancestry-path? author: author-date-order basic-regexp before: bisect bisect-all bisect-vars boundary
		branches? cherry cherry-mark cherry-pick children clear-decorations commit-header committer: count date: date-order decorate? decorate-refs: decorate-refs-exclude: dense
		diff-merges: disk-usage? do-walk encoding: exclude: exclude-first-parent-only exclude-hidden: exclude-promisor-objects expand-tabs? extended-regexp filter?
		filter-print-omitted filter-provided-objects first-parent fixed-strings format? full-diff full-history glob: graph grep: grep-reflog: header ignore-missing in-commit-order
		indexed-objects invert-grep left-only left-right log-size mailmap max-age: max-count: max-parents? maximal-only merge merges min-age: min-parents? missing? no-walk? not
		notes? object-names objects objects-edge objects-edge-aggressive oneline parents perl-regexp pretty? progress? reflog regexp-ignore-case relative-date remerge-diff remotes?
		remove-empty reverse right-only root show-linear-break? show-notes? show-notes-by-default show-pulls show-signature simplify-by-decoration simplify-merges since:
		since-as-filter: single-worktree skip: source sparse standard-notes stdin tags? timestamp topo-order unpacked until: use-bitmap-index use-mailmap walk-reflogs`
	getting = `4 6 a f k n p q t v o: all append deepen: depth: dry-run force ipv4 ipv6 keep negotiation-tip: porcelain progress prune quiet recurse-submodules? refmap: server-option:
		set-upstream shallow-exclude: shallow-since: show-forced-updates tags unshallow update-shallow verbose upload-pack!`
	merging = `n q v e s: X: S? abort allow-unrelated-histories autostash cleanup: commit compact-summary continue edit ff ff-only gpg-sign? log? overwrite-ignore progress quiet quit
		rerere-autoupdate signoff? squash stat strategy: strategy-option: summary verbose verify verify-signatures`
	picking = `e n r x m: X: S? abort allow-empty allow-empty-message cleanup: commit continue edit empty: ff gpg-sign? keep-redundant-commits mainline: quit reference
		rerere-autoupdate s signoff skip strategy: strategy-option:`
	going = `2 3 d f l m p q b: B: c: C: U: t? conflict: create: detach discard-changes force force-create: guess ignore-other-worktrees ignore-skip-worktree-bits inter-hunk-context:
		merge orphan: ours overlay overwrite-ignore patch pathspec-from-file: pathspec-file-nul progress quiet recurse-submodules? theirs track? unified:`
	naming = `a d f i l q r v D M C c m t? u: F: n? e s abbrev? all annotate cleanup: color? column? contains: copy create-reflog delete edit edit-description file: force format:
		ignore-case list local-user: merged: message: move no-contains: no-merged: omit-empty points-at: quiet recurse-submodules remotes set-upstream set-upstream-to: show-current sign
		sort: track? trailer: unset-upstream verbose verify with: without:`
)

// options has the commands of git with an option that matters here: it can start another program or write a file, or it makes a branch. What isn't in the list of its
// command counts as one that does. For those without a list, all are fine.
var options = map[string]map[string]byte{
	"log": known(history, comparing), "show": known(history, comparing), "rev-list": known(history, comparing), "reflog": known(history, comparing), "diff": known(comparing, history),
	"shortlog":   known("c e n s w? committer email group: numbered summary", history, comparing),
	"blame":      known("b c e f l n p s t w C? M? L: S: color-by-age color-lines contents: ignore-rev: ignore-revs-file: incremental line-porcelain porcelain score-debug show-email show-name show-number show-stats", history, comparing),
	"stash list": known(history, comparing), "stash show": known("u include-untracked only-untracked", history, comparing),
	"diff-files": known(comparing, history), "diff-index": known(comparing, history), "diff-tree": known(comparing, history),
	"cat-file": known("e p s t Z allow-unknown-type batch? batch-all-objects batch-check? batch-command? buffer follow-symlinks mailmap unordered use-mailmap z"),
	"describe": known("a f: abbrev? all always broken? candidates: contains debug dirty? exact-match first-parent long match: exclude: tags"),
	"help":     known("a g i m all guides info man"),
	"grep": known(`A: B: C: E F G H I L P W a c e: f: h i l m: n o p q r v w z after-context: all-match and basic-regexp before-context: break cached color? column context: count
		exclude-standard extended-regexp files-with-matches files-without-match fixed-strings full-name function-context heading ignore-case index invert-match line-number max-count:
		max-depth: name-only no-ext-grep no-textconv not null only-matching or perl-regexp quiet recurse-submodules recursive show-function text threads: untracked word-regexp`),
	"fetch":     known("P m u j: atomic auto-gc auto-maintenance filter: jobs: multiple negotiate-only prefetch prune-tags refetch submodule-prefix: update-head-ok write-commit-graph write-fetch-head", getting),
	"ls-remote": known("b h q t o: branches exit-code get-url heads quiet refs server-option: sort: symref tags upload-pack! exec!"),
	"pull":      known("r? j? rebase? jobs?", getting, merging),
	"merge":     known("m: F: file: into-name: message:", merging),
	"rebase": known(`C: S? X: f m n q r? s: v abort allow-empty-message apply autosquash autostash committer-date-is-author-date continue empty: ff force-rebase fork-point gpg-sign?
		ignore-date ignore-whitespace keep-base keep-empty merge onto: quiet quit reapply-cherry-picks rebase-merges? rerere-autoupdate reschedule-failed-exec reset-author-date root
		show-current-patch signoff skip stat strategy: strategy-option: update-refs verbose verify whitespace: x! exec!`),
	"cherry-pick": known(picking), "revert": known(picking),
	"init": known("q b: bare initial-branch: no-separate-git-dir no-template object-format: quiet ref-format: shared?"),
	"apply": known(`3 N R q v z C: p: 3way add allow-binary-replacement allow-empty allow-overlap apply binary cached check directory: exclude: ignore-space-change ignore-whitespace inaccurate-eof
		include: index intent-to-add numstat ours quiet recount reject reverse stat summary theirs unidiff-zero union verbose whitespace:`),
	"am": known(`3 b c i k m n q r s u C: S? p: 3way abort allow-empty committer-date-is-author-date continue directory: empty: exclude: gpg-sign? ignore-date ignore-space-change ignore-whitespace include:
		interactive keep keep-cr keep-non-patch message-id patch-format: quiet quit quoted-cr: reject rerere-autoupdate resolved resolvemsg: retry scissors show-current-patch? signoff skip
		utf8 verify whitespace:`),
	"mv": known("f k n v dry-run force sparse verbose"), "rm": known("f n q r cached dry-run force ignore-unmatch pathspec-file-nul pathspec-from-file: quiet sparse"),
	"restore": known(`2 3 S W m p q U: s: conflict: ignore-skip-worktree-bits ignore-unmerged inter-hunk-context: merge ours overlay patch pathspec-file-nul pathspec-from-file: progress quiet
		recurse-submodules? source: staged theirs unified: worktree`),
	"reset":  known("N p q U: auto-advance hard intent-to-add inter-hunk-context: keep merge mixed patch pathspec-file-nul pathspec-from-file: quiet recurse-submodules? refresh soft unified:"),
	"clean":  known("X d f i n q x e: dry-run exclude: force interactive quiet"),
	"switch": known(going), "checkout": known(going), "branch": known(naming), "tag": known("m:", naming),
}

// known reads lists of options. What is in an earlier one counts.
func known(lists ...string) map[string]byte {
	all := map[string]byte{}
	for _, name := range strings.Fields(strings.Join(lists, " ")) {
		kind := name[len(name)-1]
		if strings.IndexByte(":?!$", kind) >= 0 {
			name = name[:len(name)-1]
		} else {
			kind = 0
		}
		if _, there := all[name]; !there {
			all[name] = kind
		}
	}
	return all
}

// flag is an option of git, without its dashes.
type flag struct{ name, value string }

// clears maps a negated long option to the flags (and short aliases) it turns off.
var clears = map[string][]string{
	"cached": {"cached"}, "dry-run": {"dry-run", "n"}, "staged": {"staged", "S"},
	"check": {"check"}, "stat": {"stat"}, "numstat": {"numstat"}, "summary": {"summary"},
	"list": {"list", "l"}, "contains": {"contains"}, "with": {"with"}, "without": {"without"}, "merged": {"merged"}, "points-at": {"points-at"},
	"abort": {"abort"}, "continue": {"continue"}, "quit": {"quit"}, "resolved": {"resolved", "r"}, "skip": {"skip"},
}

// behind is what comes after a command of git.
type behind struct {
	flags []flag
	words []string
	runs  []string // commands that an option has git run
	odd   bool     // there is an option that isn't known, or one that has git run a command
	open  bool     // a word can turn out to be any option once the command runs
}

func (b behind) has(names ...string) bool {
	return slices.ContainsFunc(b.flags, func(f flag) bool { return slices.Contains(names, f.name) })
}

// read takes the words behind a command of git apart, in the way git does: short options can stand together in a word, such as "-qb", and the beginning of a long one
// is enough, such as "--upl".
func read(args []string, of map[string]byte) (b behind) { return take(args, of, false) }

// take is read, which with `lead` ends at the first word that isn't an option or the value of one. That and what comes after it are the words then.
func take(args []string, of map[string]byte, lead bool) (b behind) {
	if end := slices.Index(args, "--"); end >= 0 {
		b.open = slices.ContainsFunc(args[:end], unsure)
	} else {
		b.open = slices.ContainsFunc(args, unsure)
	}
	if of == nil {
		b.words = values(args)
		return b
	}
	clear := func(name string) {
		if drop, ok := clears[name]; ok {
			b.flags = slices.DeleteFunc(b.flags, func(f flag) bool { return slices.Contains(drop, f.name) })
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		add := func(name, value string, here bool) {
			kind := of[name]
			if (kind == ':' || kind == '!' || kind == '$') && !here && i+1 < len(args) {
				i++
				value, here = args[i], true
			}
			b.flags = append(b.flags, flag{name, value})
			if kind == '$' && here {
				b.words = append([]string{value}, args[i+1:]...)
				i = len(args)
			}
			if kind == '!' {
				b.odd = true
				b.runs = append(b.runs, value)
			}
		}
		switch {
		case a == "--":
			b.words = append(b.words, args[i+1:]...)
			return b
		case strings.HasPrefix(a, "--"):
			name, value, here := strings.Cut(a[2:], "=")
			base, isNo := strings.CutPrefix(name, "no-")
			if _, ok := of[name]; ok && len(name) > 1 {
				add(name, value, here)
			} else if _, ok := of[base]; isNo && !strings.HasPrefix(base, "no-") && len(base) > 1 && ok && !here {
				clear(base)
				b.flags = append(b.flags, flag{name, ""})
			} else {
				b.odd = true
				for _, long := range slices.Sorted(maps.Keys(of)) {
					if len(long) <= 1 {
						continue
					}
					if isNo && !strings.HasPrefix(base, "no-") && len(base) > 0 && strings.HasPrefix(long, base) {
						clear(long)
					}
					if strings.HasPrefix(long, name) {
						add(long, value, here)
						here = true
					}
				}
			}
		case number.MatchString(a) && a[0] == '-': // such as "-5"
		case len(a) > 1 && a[0] == '-':
			for j := 1; j < len(a); j++ {
				kind, ok := of[a[j:j+1]]
				if !ok {
					b.odd = true
					break
				}
				if kind != 0 {
					add(a[j:j+1], a[j+1:], j+1 < len(a))
					break
				}
				b.flags = append(b.flags, flag{a[j : j+1], ""})
			}
		case lead:
			b.words = args[i:]
			return b
		default:
			b.words = append(b.words, a)
		}
	}
	return b
}

// toABranch finds what "git fetch" makes or moves, as in "main:other". A branch of a remote only says what is there.
func toABranch(a string) bool {
	_, to, both := strings.Cut(a, ":")
	return both && to != "" && !strings.HasPrefix(to, "//") && !strings.HasPrefix(to, "refs/remotes/")
}

// strategies for merging are programs of git. For another name, git looks for a program that is called so.
var strategies = []string{"ours", "recursive", "ort", "resolve", "octopus", "subtree"}

// Options of git before its command that have no value. Those in calm start nothing and lead nowhere else.
var (
	calm  = []string{"--no-pager", "-P", "--no-optional-locks", "--version", "-v", "--help", "-h"}
	front = []string{"-p", "--paginate", "--bare", "--no-replace-objects", "--literal-pathspecs", "--glob-pathspecs", "--noglob-pathspecs", "--icase-pathspecs", "--no-lazy-fetch",
		"--no-advice", "--exec-path", "--html-path", "--man-path", "--info-path"}
)

// alias looks at what a name of a command of git is set to, as in "alias.p=push".
func alias(to string, depth int) Found {
	if command, ok := strings.CutPrefix(to, "!"); ok {
		return text(command, depth+1)
	}
	return git(strings.Fields(to), depth+1)
}

// helper says that an address names a remote helper program of git, such as "ext::sh".
func helper(a string) bool {
	_, rest, ok := strings.Cut(a, "::")
	return ok && !strings.Contains(a, "://") && rest != ""
}

// git says what a command of git does, by its words behind "git".
func git(args []string, depth int) (f Found) {
	if depth > deepest {
		return Found{Other: true}
	}
	odd, unclear := false, false // options in front can make git start other programs
	i := 0
	for ; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		switch a := args[i]; a {
		case "-c":
			odd = true
			if i++; i < len(args) {
				name, value, _ := strings.Cut(args[i], "=")
				if strings.HasPrefix(strings.ToLower(name), "alias.") {
					f.and(alias(value, depth))
				}
			}
		case "-C", "--git-dir", "--work-tree", "--namespace", "--config-env", "--attr-source", "--super-prefix":
			odd = true
			i++
		default:
			odd = odd || !slices.Contains(calm, a)
			unclear = unclear || !slices.Contains(calm, a) && !slices.Contains(front, a) && !strings.Contains(a, "=")
		}
	}
	if i >= len(args) {
		f.Read, f.Other = !odd, odd
		return f
	}
	sub, rest := args[i], args[i+1:]
	b := read(rest, options[sub])
	f.Push = f.Push || unclear && slices.Contains(args[i:], "push") // what is taken for the command can be the value of an option
	f.Other = f.Other || odd || b.odd
	for _, command := range b.runs {
		f.and(text(command, depth+1))
	}
	switch sub {
	case "push", "send-pack", "http-push", "remote-http", "remote-https", "remote-ssh", "remote-ext":
		f.Push = true
	case "subtree", "lfs", "svn", "p4":
		f.Push = f.Push || has(b.words[:min(len(b.words), 1)], "push", "dcommit", "submit") || sub == "subtree" && slices.Contains(b.words, "push")
		f.Commit = sub == "subtree" && !f.Push
		f.Other = f.Other || !f.Push
	case "status", "log", "diff", "show", "blame", "rev-parse", "ls-files", "ls-tree", "describe", "shortlog", "rev-list", "merge-base", "name-rev", "for-each-ref",
		"grep", "reflog", "count-objects", "fetch", "ls-remote", "version", "help":
		risky := b.odd || b.open || sub == "reflog" && has(b.words, "expire", "delete", "drop", "write") || (sub == "fetch" || sub == "ls-remote") && slices.ContainsFunc(b.words, helper)
		f.Commit = f.Commit || sub == "fetch" && (b.has("refmap") || len(b.words) > 1 && slices.ContainsFunc(b.words[1:], toABranch))
		f.Other = f.Other || risky
		f.Read = !f.Commit && !risky
	case "branch", "tag":
		lists := b.has("list", "l", "contains", "no-contains", "with", "without", "merged", "no-merged", "points-at") || sub == "tag" && b.has("n")
		f.Commit = f.Commit || len(b.words) > 0 && !lists || b.has("set-upstream-to", "u", "unset-upstream", "edit-description", "delete", "d", "D")
		f.Read = !f.Commit && !b.odd
	case "remote", "stash", "worktree":
		what := ""
		if sub == "remote" {
			what = first(rest)
		} else if len(rest) > 0 {
			what = rest[0]
		}
		if slices.Contains([]string{"", "list", "show", "get-url"}, what) && !(sub == "stash" && what == "") {
			b = read(rest[slices.Index(rest, what)+1:], options[sub+" "+what])
			f.Other = f.Other || b.open || b.odd
			f.Read = !f.Other
		} else if sub == "remote" {
			f.Other = true
		} else {
			f.Work = sub == "stash"
			f.Files = f.Work && !slices.Contains([]string{"drop", "clear", "store", "create"}, what)
			f.Commit = f.Commit || sub == "worktree" || what == "branch"
		}
	case "commit", "merge", "cherry-pick", "revert", "am", "pull", "commit-tree", "update-ref", "init", "notes", "rebase":
		f.Commit = true
		f.Other = f.Other || sub == "am" && !b.has("abort", "continue", "quit", "r", "resolved", "skip") || sub == "pull" && slices.ContainsFunc(b.words, helper) || b.open && slices.Contains([]string{"pull", "init", "rebase"}, sub) || slices.ContainsFunc(b.flags, func(o flag) bool {
			switch o.name {
			case "s", "strategy":
				return o.value != "" && !slices.Contains(strategies, o.value)
			case "r", "rebase":
				return o.value == "i" || o.value == "interactive"
			}
			return false
		})
	case "fast-import", "filter-branch", "replace", "symbolic-ref":
		f.Commit = sub != "symbolic-ref" || len(b.words) > 1 || has(rest, "-d", "--delete")
		f.Other = true
	case "switch", "checkout":
		creates := b.has("b", "B", "c", "C", "create", "force-create", "orphan", "t", "track")
		f.Commit = f.Commit || creates || b.open
		f.Work = !f.Commit
		f.Files = f.Work && sub == "checkout" || b.open && !creates || b.has("f", "force", "m", "merge", "discard-changes")
	case "add", "rm", "restore", "reset", "clean":
		f.Work = true
		switch sub {
		case "rm":
			f.Files = !b.has("cached", "n", "dry-run") || b.open || b.odd
		case "restore":
			f.Files = b.has("W", "worktree") || !b.has("S", "staged") || b.open || b.odd
		case "reset":
			f.Files = b.has("hard", "merge", "keep") || b.open || b.odd
		case "clean":
			f.Files = !b.has("n", "dry-run") || b.open || b.odd
		}
	case "apply", "mv": // these write any file, also one that the tools for files can't change, such as a hook of git
		looks := (b.has("check", "stat", "numstat", "summary") && !b.has("apply") || sub == "mv" && b.has("n", "dry-run")) && !b.open && !b.odd
		f.Work, f.Other = looks, f.Other || !looks
	case "submodule", "bisect", "config": // they can have a command in their words
		f.Other = true
		for n := 0; n+1 < len(b.words); n++ {
			w, next := b.words[n], b.words[n+1]
			from := rest[slices.Index(rest, w)+1:]
			from = from[slices.Index(from, next):]
			switch {
			case sub == "submodule" && w == "foreach" && len(from) == 1:
				f.and(text(next, depth+1))
			case sub == "submodule" && w == "foreach", sub == "bisect" && w == "run":
				f.and(call(from, depth+1))
			case sub == "config" && strings.HasPrefix(strings.ToLower(w), "alias."):
				f.and(alias(next, depth))
			}
		}
	case "for-each-repo":
		f.Other = true
		f.and(git(b.words, depth+1))
	default:
		f.Other = true
		f.hidden, f.loose = f.hidden || hazy(sub), f.loose || hazy(sub)
	}
	if f.Commit {
		f.commits = append(f.commits, []string{"git", sub})
	}
	return f
}
