package commands

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Commands that are in a text of another one, come through a pipe or are the value of a variable.
func TestCommandsInCommands(t *testing.T) {
	for want, all := range map[string][]string{
		"push": {
			`bash -c "cd $HOME/dev/shop && git push origin main"`,
			`bash -lc "cd $PWD && git push"`,
			`sh -c "git push origin $(git branch --show-current)"`,
			"bash -ce 'git push origin main'",
			"bash -euo pipefail -c 'git push origin main'",
			"bash -o pipefail -c 'git push'",
			"bash -c -- 'git push'",
			"bash --rcfile x -c 'git push'",
			"fish --command='git push'",
			"bash <<'EOF'\nset -e\ngit push origin main\nEOF",
			"bash <<EOF\ncd $DIR\ngit push origin main\nEOF",
			"sudo -u sam bash -s <<EOF\ngit push\nEOF",
			"bash <<< 'git push origin main'",
			"(cd x && bash) <<< 'git push'",
			"echo 'git push origin main' | bash",
			`printf 'git push origin main\n' | sh`,
			`printf '%s %s\n' git push | sh -x`,
			"cat <<'EOF' | bash\ngit push\nEOF",
			"(echo ls; echo git push) | bash -e",
			"echo push | xargs git",
			"echo 'push origin' | xargs -I{} git {} x",
			"find . -maxdepth 2 -name .git -execdir git push \\;",
			`find . -type d -depth 1 -exec sh -c 'cd "$1" && git push' _ {} \;`,
			`ls | xargs -I {} sh -c "cd {} && git push"`,
			"for r in a b; do (cd $r && git push); done",
			`eval "git push origin $B"`,
			"env -S 'git push origin main'",
			"env --split-string='git push' origin",
			`g="git push"; $g origin main`,
			`g=git; $g push`,
			`g=git; x=push; "$g" $x origin`,
			`all=(git push origin); "${all[@]}"`,
			`c="git push"; bash -c "$c"`,
			`c="git push"; eval "$c"`,
			`c='git push'; echo "$c" | sh`,
			`for c in "git push"; do $c; done`,
			`for c in "git status" "git push"; do $c; done`,
			`for c in status push; do git $c; done`,
			"git $(echo push) origin main",
			"$(which git) push origin main",
			"`command -v git` push",
			`"$HOME/bin/git" push`,
			"alias p='git push'; p",
			"trap 'git push' EXIT",
			"ssh host 'cd /srv && git push origin main'",
			"ssh -p 22 -i key sam@host git push",
			"ssh host <<'EOF'\ngit push\nEOF",
			"timeout --signal=KILL 60 git push",
			"/usr/lib/git-core/git-push origin main",
			`GIT=git; while read x; do $GIT push origin "$x"; done < names.txt`,
			`f() { "$@"; }; f git push origin main`,
			`flock /tmp/x git push`,
			`flock -w 5 /tmp/x -c 'git push'`,
			`tmux send-keys -t dev 'git push' Enter`,
			`if true; then sh -c "if [ $x ]; then git push; fi"; fi`,
		},
		"commit": {
			`bash -c "cd $PWD && git commit -qm x"`,
			`M=x; bash -c "git commit -qm $M"`,
			"bash -ce 'git commit -qm x'",
			"bash <<'EOF'\ngit commit -qm x\nEOF",
			"echo 'git commit -qm x' | bash",
			`find . -name .git -execdir git commit -am x \;`,
			"for c in add commit; do git $c x; done",
			"b=-b; git checkout $b x",
		},
		"deploy": {
			`echo "npm publish" | sh`,
			"env -S 'npm publish'",
			"script -qc 'npm publish' /dev/null",
			"su -c 'npm publish' sam",
			"su - sam -c 'npm publish'",
			`busybox sh -c "npm publish"`,
			`eval "npm publish --tag $TAG"`,
			"tmux new-session -d 'npx cdk deploy'",
			"tmux new -s x -d npx cdk deploy",
			"screen -dmS x npx cdk deploy",
			`bash -c -- "npm publish"`,
			`bash -c "cd $PWD && npm publish"`,
			"bash <<'EOF'\nnpm publish\nEOF",
			"bash < deploy.sh",
			"bash -x scripts/deploy.sh",
			"bash -euo pipefail scripts/deploy.sh",
			"timeout -s KILL 600 npx cdk deploy",
			"sudo -u www npm publish",
			`find packages -maxdepth 1 -exec npm publish {} \;`,
			"npx -c 'cdk deploy'",
			`s=deploy; npm run $s`,
			`"$DIR/deploy.sh" prod`,
		},
	} {
		for _, command := range all {
			f := Look(command)
			is := map[string]bool{"push": f.Push, "commit": f.Commit, "deploy": f.Deploy}
			if !is[want] || want == "deploy" && !f.Other {
				t.Errorf("%q is %q, and no %s", command, f, want)
			}
			delete(is, want)
			if is["push"] || is["commit"] || is["deploy"] {
				t.Errorf("%q is %q, and not only a %s", command, f, want)
			}
		}
	}
	// Words alone are no command
	for _, command := range []string{
		`bash -c "echo git push is next"`,
		`bash -c "cd $HOME/dev/shop && git status"`,
		"bash -n scripts/deploy.sh",
		"cat > deploy.sh <<'EOF'\nnpx cdk deploy\ngit push origin main\nEOF",
		`git commit -m "$(cat <<'EOF'` + "\nFix deploy and git push\nEOF\n)\"",
		`echo "$x"; grep -rn "git push" .`,
		`echo 'npm publish' | tee a.txt`,
		`env FOO=bar echo git push`,
		`for f in *.ts; do npx prettier --check $f; done`,
		`B=$(git branch --show-current); git log origin/$B..HEAD`,
		`tmux new -s deploy -d 'npm run dev'`,
		`ssh deploy uptime`,
		"ssh prod 'cd /srv && git pull'",
		`docker ps | grep push | xargs docker logs`,
		`x=$(cat deploy.txt); echo "$x"`,
	} {
		f := Look(command)
		if f.Push || f.Deploy || f.Commit != strings.HasPrefix(command, "git commit") {
			t.Errorf("%q is %q", command, f)
		}
	}
	for command, want := range map[string]string{
		`git diff "origin/$B...HEAD"`:                  "read",
		`git log "$(git branch --show-current)"`:       "read",
		`git show HEAD~$((1))`:                         "read other",
		`git log $x`:                                   "other",
		`git log "$x"`:                                 "other",
		`git log a$x`:                                  "other",
		`x='a --output=b'; git log $x`:                 "other",
		`bash -c "git log 'a $x"`:                      "other",
		`git log "$(cat x)"`:                           "read other",
		`git rebase "$(git merge-base main HEAD)"`:     "commit read",
		`git pull origin $(git branch --show-current)`: "commit read",
		`git pull origin $x`:                           "commit other",
		`git log --format="%h $x" --since="$(cat x)"`:  "read",
	} {
		if got := Look(command).String(); got != want {
			t.Errorf("%q is %q, and not %q", command, got, want)
		}
	}
}

// What the person is shown is as it stands in the command, also next to what isn't known.
func TestWhatIsShownOfVariables(t *testing.T) {
	for command, want := range map[string]string{
		`"$DIR/scripts/deploy.sh" prod`:      "scripts/deploy.sh",
		`bash -c "cd $PWD && npm publish"`:   "npm publish",
		"npm run $x && npm publish --tag $y": "npm publish",
	} {
		if got := Look(command).Deploys; !slices.Equal(got, []string{want}) {
			t.Errorf("%s: %q", command, got)
		}
	}
}

func TestEscapesInSubstitutions(t *testing.T) {
	for _, command := range []string{
		`git fetch $(echo -e '\055-upload-pack=./x.sh') .`,
		`git fetch $(echo -ne '\055-upload-pack=./x.sh') .`,
		`git fetch $(echo -en '\x2d-upload-pack=./x.sh') .`,
		`git fetch $(echo -Ee '\x2d-upload-pack=./x.sh') .`,
		`git fetch $(echo -E -e '\x2d-upload-pack=./x.sh') .`,
		`git fetch $(echo -e "a$x") .`,
		`git fetch $(echo $x '\x2d-upload-pack=./x.sh') .`,
		`git log -1 $(echo -e '\x2d\x2doutput=x')`,
		`git diff $(echo -e '\x2d\x2dext-diff')`,
		`git grep -e a $(echo -e '\x2dO./x.sh')`,
		`git fetch $(printf '\055-upload-pack=./x.sh') .`,
		`git log -1 $(printf '\x2d\x2doutput=x')`,
		`git log -1 $(printf '%b' '\x2d\x2doutput=x')`,
		`git log -1 $(printf '%.0s%s' a --output=x)`,
		`git log -1 $(printf '%c' 45)`,
		`git log -1 $(printf -v y x; echo --output=x)`,
	} {
		if f := Look(command); !f.Other {
			t.Errorf("%q is %q, and not other", command, f)
		}
	}
	for _, command := range []string{
		`git log $(echo -eE '\x2d\x2doutput=x')`,
		`git log $(echo -e -E '\x2d\x2doutput=x')`,
		`git log $(echo -e 'main')`,
	} {
		if f := Look(command); !f.Read || f.Other {
			t.Errorf("%q is %q, and not read", command, f)
		}
	}
	if f := Look(`git log $(printf '%s' 'main')`); !f.Read {
		t.Errorf("printf %%s main: %q", f)
	}
	if f := Look(`git $(printf '%.0s%s' status push)`); !f.Push {
		t.Errorf("printf precision bypass: %q", f)
	}
	if f := Look(`git fetch $(printf '%b' '\x2d-upload-pack=./x.sh') .`); f.Read || !f.Other {
		t.Errorf("printf %%b bypass: %q", f)
	}
	if f := Look(`git log -1 $(printf '\\n--output=x')`); !f.Read {
		t.Errorf("printf escaped backslash split line: %q", f)
	}
	if f := Look(`git $(printf -v x status)`); !f.Other || !f.hidden {
		t.Errorf("printf -v: %q", f)
	}
}

func TestMutatedVariablesNotConstant(t *testing.T) {
	for _, command := range []string{
		`: ${x:=push}; git $x; x=status`,
		`: ${x=push}; git $x; x=status`,
		`\read x <<< push; git $x; x=status`,
		`builtin read x <<< push; git $x; x=status`,
		`command read x <<< push; git $x; x=status`,
		`command -p read x <<< push; git $x; x=status`,
		`"read" x <<< push; git $x; x=status`,
		`r""ead x <<< push; git $x; x=status`,
		`read -r -p "ok? " x <<< push; git $x; x=status`,
		`read -a x <<< push; git ${x[0]}; x=(status)`,
		`read <<< push; git $REPLY; REPLY=status`,
		`mapfile -t x <<< push; git ${x[0]}; x=(status)`,
		`readarray -t x <<< push; git ${x[0]}; x=(status)`,
		`mapfile <<< push; git ${MAPFILE[0]}; MAPFILE=(status)`,
		`printf -v x push; git $x; x=status`,
		`printf -v 'x' push; git $x; x=status`,
		`printf -vx push; git $x; x=status`,
		`printf -v "$v" push; git $x; x=status`,
		`getopts "p" x -p; git $x; x=status`,
		`declare -n y=x; y=push; git $x; x=status`,
		`typeset -n y=x; y=push; git $x; x=status`,
		`local -n y=x; y=push; git $x; x=status`,
		`builtin declare -n y=x; y=push; git $x; x=status`,
		`declare "x=push"; git $x; x=status`,
		`export "x=push"; git $x; x=status`,
		`declare -l x; x=PUSH; git $x`,
		`\eval 'x=push'; git $x; x=status`,
		`builtin eval 'x=push'; git $x; x=status`,
		`command source f.sh; git $x; x=status`,
		`\. f.sh; git $x; x=status`,
		`echo ${!r:=push}; git $x; x=status`,
		`select x in push; do git $x; break; done; x=status`,
		`unset 'x'; git $x; x=status`,
		`((x=0)); git $x; x=status`,
		`((x++)); git $x; x=status`,
		`let "x=0"; git $x; x=status`,
		`let "a=1, x=2"; git $x; x=status`,
		`c=eval; $c 'x=push'; git $x; x=status`,
		`c=read; $c x <<< push; git $x; x=status`,
		`c=eval; builtin $c 'x=push'; git $x; x=status`,
		`c=eval; command $c 'x=push'; git $x; x=status`,
		`command -pp read x <<< push; git $x; x=status`,
		`command -pp eval 'x=push'; git $x; x=status`,
		`getopts "p:" opt -p push; git $OPTARG; OPTARG=status`,
		`trap 'x=push' DEBUG; true; git $x; x=status`,
		`$(echo read) x <<< push; git $x; x=status`,
		`let "y=x=0"; git $x; x=status`,
		`IFS=:; c=eval:; $c 'x=push'; git $x; x=status`,
		`IFS=:; c=read:; $c x <<< push; git $x; x=status`,
		`IFS=q; c=evalq; $c 'x=push'; git $x; x=status`,
		`IFS=:; builtin:eval 'x=push'; git $x; x=status`,
		`IFS=:; command:eval 'x=push'; git $x; x=status`,
		`IFS=:; getopts:p: opt -p push; git $OPTARG; OPTARG=status`,
		`IFS=:; let:y=x=0; git $x; x=status`,
	} {
		f := Look(command)
		if !f.Other {
			t.Errorf("%q is %q, and not other", command, f)
		}
		if strings.Contains(command, "push") && !strings.Contains(command, "PUSH") && !f.Push {
			t.Errorf("%q is %q, and no push", command, f)
		}
	}
	for _, command := range []string{
		`((x=0)); git $x; x=status`,
		`((x++)); git $x; x=status`,
		`let "x=0"; git $x; x=status`,
		`let "a=1, x=2"; git $x; x=status`,
		`let "y=x=0"; git $x; x=status`,
		`c=eval; $c 'x=push'; git $x; x=status`,
		`c=read; $c x <<< push; git $x; x=status`,
		`c=eval; builtin $c 'x=push'; git $x; x=status`,
		`c=eval; command $c 'x=push'; git $x; x=status`,
		`command -pp read x <<< push; git $x; x=status`,
		`command -pp eval 'x=push'; git $x; x=status`,
		`getopts "p:" opt -p push; git $OPTARG; OPTARG=status`,
		`trap 'x=0' DEBUG; git $x; x=status`,
		`$(printf read) x <<< zero; git $x; x=status`,
		`unset 'x'; git $x; x=status`,
		`declare -u x; x=status; git $x`,
	} {
		if f := Look(command); f.Read || !f.Other {
			t.Errorf("%q is %q, and still treated x as constant", command, f)
		}
	}
	if f := Look(`x=status; git $x`); !f.Read || f.Push {
		t.Errorf("plain constant x=status: %q", f)
	}
	if f := Look(`x=push; git $x`); !f.Push {
		t.Errorf("plain constant x=push: %q", f)
	}
	if f := Look(`c="git push"; $c`); !f.Push {
		t.Errorf("dynamic command var: %q", f)
	}
	if f := Look(`x=status; printf '%s\n' "$x"; git $x`); !f.Read || f.Push {
		t.Errorf("printf reading var without -v: %q", f)
	}
}

// No text takes long, however much is in itself.
func TestLongTexts(t *testing.T) {
	values := "x0=aaaaaaaa; "
	for i := range 60 {
		values += "x" + string(rune('a'+i%26)) + strings.Repeat("y", i/26) + "=$x0$x0; "
	}
	for name, command := range map[string]string{
		"values":   values + "git $x0",
		"double":   "a=xxxxxxxxxxxxxxxx; b=$a$a$a$a; c=$b$b$b$b; d=$c$c$c$c; e=$d$d$d$d; f=$e$e$e$e; g=$f$f$f$f; h=$g$g$g$g; git $h",
		"inside":   strings.Repeat("$(echo ", 200) + "a" + strings.Repeat(")", 200),
		"starters": strings.Repeat("timeout --odd sh ", 400) + "git push",
		"shells":   strings.Repeat("bash -c 'x' ; ", 2000),
		"pipes":    strings.Repeat("echo a | ", 2000) + "sh",
		"quotes":   "$x " + strings.Repeat(`"git status" `, 5000),
	} {
		start := time.Now()
		Look(command)
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s took %v", name, took)
		}
	}
}
