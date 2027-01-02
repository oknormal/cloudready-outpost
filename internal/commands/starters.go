package commands

import (
	"path"
	"slices"
	"strings"
)

// starters are programs that only start what comes behind them, with their options, as in git.go.
var starters = map[string]map[string]byte{
	"env":     known("i v 0 u: C: P: S! a: argv0: block-signal? chdir: debug default-signal? ignore-environment ignore-signal? null split-string! unset:"),
	"timeout": known("f p v k: s: foreground kill-after: preserve-status signal: verbose"), "gtimeout": known("f p v k: s: foreground kill-after: preserve-status signal: verbose"),
	"nice": known("n: adjustment:"), "ionice": known("t c: n: p: class: classdata: ignore"), "nohup": known(), "setsid": known("c f w ctty fork wait"),
	"command": known("p"), "builtin": known(), "exec": known("c l a:"), "time": known("a p q v f: o: append format: output: portability quiet verbose"),
	"stdbuf": known("i: o: e: input: output: error:"), "caffeinate": known("d i m s u t: w:"), "winpty": known(), "call": known(), "busybox": known(), "unbuffer": known("p"),
	"xargs": known(`0 o p r t x E: I: J: L: P: R: S: a: d: e? i? l? n: s: arg-file: delimiter: eof? exit interactive max-args: max-chars: max-lines? max-procs: no-run-if-empty null
		open-tty process-slot-var: replace? verbose`),
	"sudo": known(`A B E H K P S b e i k l n s v C: D: R: T: U: a: c: g: h: p: r: t: u: askpass background chdir: chroot: close-from: command-timeout: group: host: login
		non-interactive other-user: preserve-env? preserve-groups prompt: remove-timestamp reset-timestamp role: set-home shell stdin type: user:`),
	"doas": known("L n s a: C: u:"), "strace": known("C D F T c f i k q r t v w x y E: I: O: P: S: a: b: e: o: p: s: u:"), "chroot": known("groups: skip-chdir userspec:"),
	"npx": known(`q s y c! p: w: cache: call! ignore-existing include-workspace-root loglevel: no no-install offline package: prefer-offline prefer-online prefix: quiet registry:
		silent userconfig: workspace: workspaces yes`),
	"bunx": known("p: bun package: silent verbose"), "pnpx": known("c p: package: shell-mode silent"),
	"uvx":      known("p: q v w: env-file: from: index-url: isolated no-cache python: quiet refresh verbose with: with-editable: with-requirements:"),
	"watch":    known("b c d? e g n: p q: t w x beep chgexit color differences? errexit equexit: exec interval: no-title no-wrap precise"),
	"parallel": known("j: k n: N: X a: bar colsep: delay: dry-run eta group halt: jobs: joblog: keep-order line-buffer max-args: no-notice null progress results: retries: tag timeout: ungroup"),
	"wsl":      known("d: e u: cd: distribution: exec shell-type: system user:"),
	"xvfb-run": known("a l e: f: n: p: s: w: auto-display auto-servernum error-file: listen-tcp server-args: server-num: wait:"),
}

// started is what one of the starters starts, behind its own options.
func started(name string, args []string, depth int) (f Found) {
	b := take(args, starters[name], true)
	for _, command := range b.runs {
		f.and(text(strings.Join(append([]string{command}, b.words...), " "), depth+1))
	}
	if len(b.runs) > 0 {
		return f
	}
	words := b.words
	for len(words) > 0 && (assignment.MatchString(words[0]) || duration.MatchString(words[0])) {
		words = words[1:]
	}
	if name == "chroot" && len(words) > 0 {
		words = words[1:]
	}
	if len(words) == 0 {
		return f
	}
	if slices.Contains([]string{"npx", "bunx", "pnpx", "uvx"}, name) {
		words = append([]string{unversioned(words[0])}, words[1:]...)
	}
	f.and(call(words, depth+1))
	if name == "watch" && len(words) == 1 { // it gives them to a shell
		f.and(text(words[0], depth+1))
	}
	if b.odd { // the first word can be the value of an option that isn't known
		for i, a := range words[1:] {
			if name := program(path.Base(strings.ReplaceAll(a, `\`, "/"))); name == "git" || name == "gh" || slices.Contains(shells, name) {
				f.and(call(words[i+1:], depth+1))
				break
			}
		}
	}
	return f
}

// text is look for one that another command gets as a word.
func text(command string, depth int) Found {
	f := look(command, depth)
	f.hidden = f.hidden || hazy(command)
	return f
}

// inShell is what a shell runs: the text behind -c, a script, or what comes from its input.
func inShell(args []string, depth int) (f Found) {
	inline, checks := false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-" || a == "--":
		case a == "--rcfile" || a == "--init-file":
			i++
		case a == "--command":
			inline = true
		case strings.HasPrefix(a, "--command="):
			return text(a[len("--command="):], depth)
		case strings.HasPrefix(a, "--"):
		case len(a) > 1 && (a[0] == '-' || a[0] == '+'):
			inline = inline || a[0] == '-' && strings.Contains(a, "c")
			checks = checks || a[0] == '-' && strings.Contains(a, "n")
			if strings.ContainsAny(a, "oO") { // the name of an option comes next
				i++
			}
			if a[0] == '-' && strings.Contains(a, "s") && !inline {
				f.fed = true
				return f
			}
		case checks: // it only reads it
			return f
		case inline:
			return text(a, depth)
		default:
			f.goes(a)
			f.hidden = unsure(a)
			return f
		}
	}
	f.fed = !inline
	return f
}

// Options of programs that start something in a way of their own.
var (
	ofSu     = known("c! f l m p P G: g: h: s: w: command! fast group: login preserve-environment pty session-command! shell: supp-group: user: whitelist-environment:")
	ofScript = known(`a e f q t? B: E: I: O: T: c! m: o: append command! echo: flush force log-in: log-io: log-out: log-timing: logging-format: output-limit: quiet return timing?`)
	ofFlock  = known("F e n o s u v x E: w: close conflict-exit-code: exclusive nb no-fork nonblock shared timeout: unlock verbose wait:")
	ofSSH    = known("4 6 A C G K M N T V X Y a f g k n q s t v x y B: D: E: F: I: J: L: O: Q: R: S: W: b: c: e: i: l: m: o: p: w:")
	ofTmux   = known("2 C D N l u v L: S: T: c! f:")
	ofWindow = known("A D E H I K M P R S X Z a b d f h k l v N: F: c: e: n: p: s: t: x: y:")
	ofScreen = known("A D L O R U a d i l m q r v x S: T: X c: e: h: p: s: t:")
)

// Commands of tmux that start something.
var windows = []string{"new", "new-session", "neww", "new-window", "splitw", "split-window", "respawn-pane", "respawn-window", "send", "send-keys"}

// other is what these programs start, by the words behind them. It isn't ok for all that aren't among them.
func other(name string, args []string, depth int) (f Found, ok bool) {
	switch name {
	case "alias":
		for _, a := range args {
			if _, command, ok := strings.Cut(a, "="); ok {
				f.and(text(command, depth))
			}
		}
	case "trap":
		if args = values(args); len(args) > 1 {
			f = text(args[0], depth)
		}
	case "concurrently":
		for _, a := range args {
			if strings.Contains(a, " ") {
				f.and(text(a, depth))
			}
		}
	case "find", "fd", "fdfind":
		for i, a := range args {
			if slices.Contains([]string{"-exec", "-execdir", "-ok", "-okdir", "-x", "-X", "--exec", "--exec-batch"}, a) {
				command := args[i+1:]
				if end := slices.IndexFunc(command, func(a string) bool { return a == ";" || a == "+" }); end >= 0 {
					command = command[:end]
				}
				f.and(call(command, depth))
			}
		}
	case "su", "script":
		of := ofSu
		if name == "script" {
			of = ofScript
		}
		for _, command := range read(args, of).runs {
			f.and(text(command, depth))
		}
	case "flock": // the first word is the file
		b := take(args, ofFlock, true)
		if len(b.words) > 2 && (b.words[1] == "-c" || b.words[1] == "--command") {
			f = text(strings.Join(b.words[2:], " "), depth)
		} else if len(b.words) > 1 {
			f = call(b.words[1:], depth)
		}
	case "ssh":
		b := take(args, ofSSH, true)
		if len(b.words) > 1 {
			f = text(strings.Join(b.words[1:], " "), depth)
		}
		f.fed = len(b.words) == 1
		f.Commit, f.Commits, f.commits = false, nil, nil // on another computer it is no commit of this project
	case "tmux":
		if b := take(args, ofTmux, true); len(b.words) > 0 && slices.Contains(windows, b.words[0]) {
			f = either(take(b.words[1:], ofWindow, true).words, depth)
		}
	case "screen":
		f = either(take(args, ofScreen, true).words, depth)
	default:
		return f, false
	}
	return f, true
}

// either is one command as a text, or as several words.
func either(words []string, depth int) Found {
	if len(words) == 1 || len(words) > 1 && strings.Contains(words[0], " ") {
		return text(words[0], depth)
	}
	return call(words, depth)
}
