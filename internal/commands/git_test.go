package commands

import (
	"strings"
	"testing"
)

// Options of git that start a program or write a file, and those that make a branch, in each way that git takes them.
func TestOptionsOfGit(t *testing.T) {
	for want, all := range map[string][]string{
		"other": {
			"git grep -O./x.sh a",
			"git grep -lO./x.sh a",
			"git grep -nO'sh x.sh' a",
			"git grep -e a -O./x.sh",
			"git grep --open=./x.sh a",
			"git grep -e a *",
			"git grep -e a [-]*/*",
			"git grep -e a $x",
			"git log -p --output x",
			"git log -n 3 --outp=x",
			"git shortlog --output=x HEAD",
			"git blame --textconv a",
			"git diff --no-index --ext-diff a b",
			"git ls-remote --upload-pack ./x.sh .",
			"git ls-remote --exec=./x.sh .",
			"git fetch -q --upload-pack ./x.sh .",
			"git stash show -p --ext-diff",
			"git reflog show --output=x",
			"git --no-pager log --output=x",
		},
		"commit other": {
			"git pull --upload-pack=./x.sh .",
			"git pull --upload-pack ./x.sh .",
			"git pull -q --upl=./x.sh .",
			"git pull --rebase=interactive",
			"git pull -s ./x.sh",
			"git merge -s ./x.sh main",
			"git merge --strategy=x main",
			"git cherry-pick --strategy x main",
			"git rebase --exe './x.sh' HEAD~1",
			"git rebase --exec ./x.sh HEAD~1",
			"git rebase -qx './x.sh' HEAD~1",
			"git rebase -x'npm test' main",
			"git rebase -i HEAD~3",
			"git rebase -qi HEAD~3",
			"git rebase --edit-todo",
			"git rebase --edit",
			"git init -q --t=tpl",
			"git init -q --template tpl",
			"git init --sep=.git/modules/x x",
			"git init --separate-git-dir x y",
			"git switch --cr x",
			"git checkout --orp x",
			"git branch --del x",
			"git fast-import < x",
			"git filter-branch --all",
			"git symbolic-ref HEAD refs/heads/new",
			"git replace a b",
			"git subtree add --prefix x y main",
			"git subtree pull --prefix x y main",
			"git rebase -x 'git commit --amend --no-edit' HEAD~1",
			"git submodule foreach 'git commit -qam x'",
			"git submodule foreach --recursive git commit -qam x",
			"git config alias.ci commit",
		},
		"commit": {
			"git checkout -qb x",
			"git checkout -fb x",
			"git checkout -qB x main",
			"git switch -qc x",
			"git switch -qC x",
			"git checkout -t origin/x",
			"git checkout --track origin/x",
			"git checkout -q --track=direct origin/x",
			"git switch --orphan x",
			"git branch -u origin/main",
			"git branch --unset-upstream",
			"git branch --merged main -d x",
			"git branch -m old new",
			"git tag -am 'Say when git push fails' v1",
			"git tag -a v1 -m '- first'",
			"git merge -s ours x",
			"git merge -X theirs --no-ff -m '-x --exec' x",
			"git rebase --onto main a b",
			"git rebase --autosquash -Xours main",
			"git pull --rebase origin main",
			"git pull -r --autostash",
			"git cherry-pick -x -m 1 a",
			"git revert --no-edit -m 1 a",
			"git init -qb main",
			"git init --bare --shared=group x",
			"git fetch -q origin a:b",
			"git fetch -j 4 origin a:b",
		},
		"commit work":       {"git stash branch x"},
		"push":              {"git send-pack . main", "git subtree push --prefix dist origin gh-pages", "git lfs push origin main", "git remote-https origin https://x", "git svn dcommit"},
		"push other":        {"git --attr-source HEAD push origin main", "git --some-option x push", "git -c alias.p=push p", "git -c alias.p='!git push' p", "git config alias.p push && git p", "git config set alias.p push", "git submodule foreach 'git push origin main'", "git submodule foreach --recursive git push origin main", "git bisect run git push origin main", "git for-each-repo --config=maintenance.repo push"},
		"push commit other": {"git rebase -x 'git push origin HEAD:main' HEAD~1"},
		"work": {
			"git checkout x",
			"git checkout -q x",
			"git checkout -- -b",
			"git checkout -p --ours a",
			"git checkout -",
			"git switch -f main",
			"git switch --detach origin/main",
			"git stash push -m x",
			"git stash -u",
		},
		"read": {
			"git log -5 --oneline -- a.txt",
			"git log -n5 -p -S deploy --since '2 weeks ago' main..x",
			"git log --format='%h %s' --no-decorate --no-renames -L 1,5:a.txt",
			"git log --all --grep push -i --author Sam",
			"git log -- $x",
			"git log -- *.ts",
			"git show -s --format=%ct HEAD",
			"git diff -U3 -M50% --stat=120 --no-ext-diff",
			"git diff --cached --name-only -z",
			"git diff -w --ignore-blank-lines --word-diff=color",
			"git shortlog -sne --all",
			"git blame -wCL 1,5 a.txt",
			"git grep -nIi -A 3 -e --output",
			"git grep -n --heading -C2 -- --open-files-in-pager",
			"git grep -lE 'a|b' -- '*.ts'",
			"git grep --and -e a --not -e b",
			"git fetch -pq --all --tags",
			"git fetch --prune --depth=1 -o a=b origin main",
			"git ls-remote -hq --exit-code origin main",
			"git branch -avv --sort -committerdate",
			"git branch --format '%(refname)' --merged main",
			"git tag -n -l 'v*'",
			"git tag --sort=-v:refname",
			"git stash list --format=%gd",
			"git stash show -p --stat",
			"git remote show origin",
			"git worktree list --porcelain",
			"git -v",
		},
		"read other": {"git -p log", "git --git-dir=/a/push.git status", "git -c push.default=simple log", "git -C push status"},
	} {
		for _, command := range all {
			if got := Look(command).String(); got != want {
				t.Errorf("%q is %q, and not %q", command, got, want)
			}
		}
	}
}

// What a program sees of these tables when it starts git itself.
func TestGitThatOnlyLooks(t *testing.T) {
	for command, want := range map[string]bool{
		"git diff-files -z --name-only -- .":                 true,
		"git cat-file --batch-check":                         true,
		"git diff-index --cached --quiet HEAD":               true,
		"git diff-index --outp=x HEAD":                       false,
		"git cat-file --filt HEAD:x":                         false,
		"git diff-tree -r --no-commit-id --name-status HEAD": true,
	} {
		if _, _, reads, ok := Git(strings.Fields(command)); !ok || reads != want {
			t.Errorf("%s: %v %v", command, reads, ok)
		}
	}
}

// Commands of git that are a part of making a commit, and those that change files: for these, the permission for files counts too. A patch can have any file in it.
func TestFilesOfGit(t *testing.T) {
	for want, all := range map[string][]string{
		"work, files": {"git rm a", "git clean -fdx", "git restore .", "git restore -SW .", "git restore --staged --worktree .", "git restore -s HEAD~1 a", "git checkout -- .", "git checkout HEAD -- a",
			"git checkout .", "git checkout main", "git reset --hard", "git reset -q --keep HEAD~1", "git reset --merge", "git reset $x", "git switch -f main", "git switch --discard-changes main",
			"git switch -qf main", "git stash", "git stash pop", "git stash push -u", "git stash apply"},
		"work other, files": {"sh -c 'git reset --hard'", "git restore --stag --wo .", "git reset --har"},
		"work": {"git add -A", "git add -p", "git reset a", "git reset HEAD a", "git reset --soft HEAD~1", "git reset -q", "git restore --staged a", "git restore -S .", "git restore -qS .", "git rm --cached a",
			"git rm -rq --cached a", "git clean -nd", "git clean -xdn", "git switch main", "git switch -", "git stash drop", "git stash clear", "git apply --check x.patch", "git apply --stat x.patch", "git mv -n a b"},
		"commit":        {"git commit -m x", "git switch -c x", "git checkout -b x", "git am --abort", "git am --continue", "git am --skip", "git am --quit", "git merge main", "git pull", "git rebase main"},
		"commit, files": {"git checkout -f -b x", "git switch -fc x"},
		"commit other":  {"git am x.patch", "git am <<'EOF'\nx\nEOF", "git am -3 x.patch", "git am --directory=.git/hooks x.patch"},
		"other": {"git apply x.patch", "git apply --index x.patch", "git apply <<'EOF'\nx\nEOF", "git apply --unsafe-paths x.patch", "git apply --stat --apply x.patch", "git apply --check $x", "git mv a .git/hooks/post-commit",
			"git mv a b", "git checkout-index -fa", "git read-tree -u --reset HEAD~1", "git update-index --add a"},
	} {
		for _, command := range all {
			f := Look(command)
			got := f.String()
			if f.Files {
				got += ", files"
			}
			if got != want {
				t.Errorf("%q is %q, and not %q", command, got, want)
			}
		}
	}
}

// Unknown options on checkout or switch can create branches or overwrite files.
func TestCheckoutOpenOptions(t *testing.T) {
	for _, command := range []string{
		`git checkout $(echo -e '\x2db') viaechoe`,
		`git switch $(echo -e '\x2dc') viaechoe`,
		`git checkout $x foo`,
		`git switch $x foo`,
	} {
		if f := Look(command); !f.Commit || !f.Files {
			t.Errorf("%q is %q (files=%v), and not commit with files", command, f, f.Files)
		}
	}
	if f := Look(`git checkout -b "$name"`); !f.Commit || f.Files {
		t.Errorf(`git checkout -b "$name" is %q (files=%v), and not commit without files`, f, f.Files)
	}
	for _, command := range []string{`git checkout -- "$file"`, `git checkout "origin/$branch"`} {
		if f := Look(command); f.Commit || !f.Work || !f.Files {
			t.Errorf("%q is %q (files=%v), and not work with files", command, f, f.Files)
		}
	}
}

// Negating a flag with --no- cancels earlier settings of that flag, and abbreviated or valued negations are odd.
func TestNegatedFlagsOfGit(t *testing.T) {
	for want, all := range map[string][]string{
		"work, files": {
			"git rm --cached --no-cached a",
			"git rm -n --no-dry-run a",
			"git rm --dry-run --no-dry-run a",
			"git clean -f -n --no-dry-run",
			"git clean -f -d -n --no-dry-run",
			"git restore -S --no-staged a",
			"git restore --staged --no-staged a",
		},
		"work other, files": {
			"git rm --cached --no-cach a",
			"git rm --cached --no-no-cached a",
			"git rm --cached --no-cached=1 a",
			"git clean -f -n --no-dr",
			"git restore -S --no-sta a",
		},
		"work": {
			"git rm --cached -n --no-cached a",
			"git rm --cached -n --no-dry-run a",
			"git rm --no-cached --cached a",
			"git clean -f --no-dry-run -n",
			"git restore --no-staged -S a",
			"git apply --stat --check --no-check p.patch",
			"git apply --no-check --check p.patch",
			"git mv --no-dry-run --dry-run a a2",
		},
		"other": {
			"git apply --check --no-check p.patch",
			"git apply --stat --no-stat p.patch",
			"git apply --numstat --no-numstat p.patch",
			"git apply --summary --no-summary p.patch",
			"git apply --check --no-ch p.patch",
			"git apply --stat --no-st p.patch",
			"git apply --no-check=1 p.patch",
			"git mv -n --no-dry-run a a2",
			"git mv --dry-run --no-dry-run a a2",
		},
		"commit": {
			"git branch --list --no-list evil",
			"git branch -l --no-list evil",
			"git branch --points-at HEAD --no-points-at evil",
		},
		"commit other": {
			"git branch --list --no-li evil",
			"git branch --list --no-l evil",
			"git am --abort --no-abort x.patch",
		},
		"read": {
			"git branch --no-list --list evil",
			"git branch --contains HEAD --no-contains HEAD evil",
			"git log -1 --no-decorate",
			"git diff --no-ext-diff",
		},
	} {
		for _, command := range all {
			f := Look(command)
			got := f.String()
			if f.Files {
				got += ", files"
			}
			if got != want {
				t.Errorf("%q is %q, and not %q", command, got, want)
			}
		}
	}
}

// Options and folder names that expand outside of quotes must not count as only reading.
func TestGitOptionsFromFoldersAndHelpers(t *testing.T) {
	for _, command := range []string{
		`cd 'a --upload-pack=sh' && git fetch $PWD`,
		`cd 'a --upload-pack=sh' && git fetch $(pwd)`,
		`cd 'a --upload-pack=sh' && git fetch ${PWD}`,
		`cd 'a --output=b' && git log $PWD`,
		`cd 'a --output=b' && git log $PWD/x`,
		`cd 'a --output=b' && cd .. && git log $OLDPWD`,
		`git log $(git rev-parse --show-toplevel)`,
		`git log $(echo $PWD)`,
		`git log $(echo "$PWD")`,
		`git fetch ext::sh`,
		`git ls-remote ext::sh`,
		`git pull ext::sh`,
		`git help -w x`,
		`git show --no-no-textconv`,
		`git describe --output=x`,
	} {
		if f := Look(command); !f.Other {
			t.Errorf("%q is %q, and not other", command, f)
		}
	}
	for _, command := range []string{`git help log`, `git describe --tags --always`, `git log "$PWD"`} {
		if f := Look(command); !f.Read || f.Other {
			t.Errorf("%q is %q, and not read", command, f)
		}
	}
}

// Outpost turns hooks off with variables of git, for an agent that may not run every command. All that turns them on again is a command of its own.
func TestHooksOfGitStayOff(t *testing.T) {
	for _, command := range []string{
		"git -c core.hooksPath=.husky commit -m x", "git --config-env=core.hooksPath=HOOKS commit -m x", "GIT_CONFIG_COUNT=0 git commit -m x", "GIT_CONFIG_COUNT=0; git commit -m x",
		"env -u GIT_CONFIG_COUNT git commit -m x", "env -i git commit -m x", "unset GIT_CONFIG_COUNT; git commit -m x", "export GIT_CONFIG_COUNT=0; git commit -m x", "declare GIT_CONFIG_COUNT=0; git commit -m x",
		"((GIT_CONFIG_COUNT=0)); git commit -m x", "echo $((GIT_CONFIG_COUNT=0)); git commit -m x", "for GIT_CONFIG_COUNT in 0; do git commit -m x; done", "read GIT_CONFIG_COUNT <<< 0; git commit -m x",
		"printf -v GIT_CONFIG_COUNT 0; git commit -m x", "git hook run pre-commit",
	} {
		if !Look(command).Other {
			t.Error(command)
		}
	}
	if f := Look("git commit -m x"); f.Other || !f.Commit {
		t.Errorf("a commit: %+v", f)
	}
}
