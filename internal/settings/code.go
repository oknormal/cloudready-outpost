package settings

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Programs that take a script as a word of their command. The words of anybody in the chat would be commands there.
var (
	shells = regexp.MustCompile(`^(?:(?:ba|rba|z|da|k|mk|fi|a|c|tc|nu)?sh|nu|xonsh)$`)
	// languages have the flags after which a script comes, and those with a value that is something else.
	languages = []struct{ name, script, other *regexp.Regexp }{
		{regexp.MustCompile(`^(?:python|pypy)[\d.]*w?$`), regexp.MustCompile(`^-[bdiEIOPqRsSuvx]*c$`), regexp.MustCompile(`^(?:-[WX]|--check-hash-based-pycs)$`)},
		{regexp.MustCompile(`^(?:node|nodejs|bun|deno|tsx|ts-node)$`), regexp.MustCompile(`^(?:-e|-p|-pe|--(?:eval|print))$`),
			regexp.MustCompile(`^(?:-[rC]|--(?:env-file(?:-if-exists)?|require|import|loader|experimental-loader|conditions|input-type|title|inspect-port|watch-path|preload|cwd|config))$`)},
		{regexp.MustCompile(`^perl[\d.]*$`), regexp.MustCompile(`^-[0-7aclnpstuwFiTUWX]*[eE]$`), regexp.MustCompile(`^-I$`)},
		{regexp.MustCompile(`^ruby[\d.]*$`), regexp.MustCompile(`^-[0-7acdilnpsvwFSUW]*e$`), regexp.MustCompile(`^-[IrC]$`)},
		{regexp.MustCompile(`^php[\d.]*$`), regexp.MustCompile(`^(?:-[rBRE]|--(?:run|process-(?:begin|code|end)))$`), regexp.MustCompile(`^-[cdz]$`)},
		{regexp.MustCompile(`^(?:lua[\d.]*|luajit|osascript|r|rscript|elixir|iex|julia|groovy|expect)$`), regexp.MustCompile(`^(?:-[eEc]|--(?:eval|print|rpc-eval))$`), regexp.MustCompile(`^(?:-[lLrS]|-p[ar]|--project)$`)},
		{regexp.MustCompile(`^(?:g?n?vim?|emacs|erl)$`), regexp.MustCompile(`^(?:-c|--cmd|--?eval|--?execute|--?insert)$`), regexp.MustCompile(`^(?:-[uTlsLf]|--?(?:load|funcall|pa|pz|sname|name|config))$`)},
		{regexp.MustCompile(`^(?:[gmn]?awk|g?sed)$`), regexp.MustCompile(`^(?:-[a-z]*e|--(?:source|expression))$`), regexp.MustCompile(`^-[Fl]$`)},
	}
	// onOff are flags without a value, so what comes next is the script. With named it is one by its name.
	onOff = regexp.MustCompile(`^--(?:no-.*|bun|inspect(?:-brk)?|experimental-.*|enable-.*|trace-.*|harmony.*|watch|silent|smol|hot|allow-.*|test|check|use-.*)$`)
	named = regexp.MustCompile(`(?i)\.(?:[cm]?[jt]sx?|py|rb|pl|php|lua|wasm)$`)

	// wrappers give a text to a shell after these flags. Behind the first word of some, the flags are those of another program.
	wrappers = []struct {
		name, script, other *regexp.Regexp
		ends                bool
	}{
		{regexp.MustCompile(`^(?:su|runuser|script|flock)$`), regexp.MustCompile(`^(?:-[a-z]*c|--(?:session-)?command)$`), nil, false},
		{regexp.MustCompile(`^nix-shell$`), regexp.MustCompile(`^--(?:run|command)$`), nil, false},
		{regexp.MustCompile(`^(?:npx|npm|pnpm)$`), regexp.MustCompile(`^(?:-c|--call|--shell-mode)$`), regexp.MustCompile(`^(?:-[pwC]|--(?:package|workspace|prefix|dir|filter))$`), true},
		{regexp.MustCompile(`^env$`), regexp.MustCompile(`^(?:-[a-z0]*S|--split-string)$`), regexp.MustCompile(`^(?:-[uC]|--(?:unset|chdir))$`), true},
	}
	whole = regexp.MustCompile(`^(?:ssh|wsl|tmux|watch|parallel|g?make|just)$`) // all that they get is one, or goes into one

	// starters start the program that they are told, behind flags of their own.
	starters = regexp.MustCompile(`^(?:env|docker|podman|nerdctl|kubectl|sudo|doas|su|runuser|timeout|nice|ionice|nohup|setsid|stdbuf|time|strace|xvfb-run|npx|npm|pnpm|bunx|uvx?|poetry|pipx|conda|mise|asdf|` +
		`direnv|nix|nix-shell|flatpak|toolbox|distrobox|systemd-run|firejail|bwrap|script|flock|ssh|wsl|tmux|screen|busybox|chroot|unshare|nsenter|proot|caffeinate|arch|unbuffer|winpty|cmd|pwsh|powershell)$`)

	ofCmd      = regexp.MustCompile(`(?i)^(?:/[a-z](?::\w+)?)*/[ckr]`)
	aFile      = regexp.MustCompile(`(?i)^[-/]f(?:i(?:le?)?)?$`)
	aText      = regexp.MustCompile(`(?i)^[-/](?:commandwithargs|cwa)$`)
	allText    = regexp.MustCompile(`(?i)^[-/](?:c|co|com|comm|comma|comman|command|e|ec|en|enc[a-z]*)$`)
	withOption = regexp.MustCompile(`(?i)^[-/](?:wo[a-z]*|wd|ex[a-z]*|ep|v[a-z]*|inp[a-z]*|if|o[a-z]*|config[a-z]*|cus[a-z]*|settings[a-z]*|w|wi[a-z]*|ps[a-z]*)$`)
)

// isCode says which program would take a message for a script, or -1.
func isCode(command []string) int {
	first := ""
	for i, program := range command {
		name := strings.TrimSuffix(strings.ToLower(filepath.Base(program)), ".exe")
		if i == 0 {
			first = name
		}
		started := i == 0 || starters.MatchString(first)
		entry := i > 0 && command[i-1] == "--entrypoint"
		if of, ok := strings.CutPrefix(program, "--entrypoint="); ok {
			name, entry = strings.TrimSuffix(strings.ToLower(filepath.Base(of)), ".exe"), true
		}
		// Such as "--shell bash", which only says something to the agent. Behind a program that starts others it can be the one that it starts
		value := i > 0 && strings.HasPrefix(command[i-1], "-") && command[i-1] != "--" && !strings.Contains(command[i-1], "=") &&
			(!started || strings.HasPrefix(command[i-1], "--") && shells.MatchString(name))
		if entry { // of a container, which has its name and more before what is for this program
			at := slices.IndexFunc(command[i+1:], func(w string) bool { return strings.HasPrefix(w, "-") && strings.ContainsAny(w[len(w)-1:], "cep") })
			if at >= 0 && takesCode(name, command[i+1+at:], true, false) {
				return i
			}
		}
		if takesCode(name, command[i+1:], started, value) {
			return i
		}
	}
	return -1
}

func takesCode(name string, words []string, started, value bool) bool {
	has := func(word string) bool { return strings.Contains(word, AWord) }
	all := func(words []string) bool { return slices.ContainsFunc(words, has) }
	switch {
	case shells.MatchString(name):
		return shellCode(words, value)
	case value:
		return false
	case name == "cmd":
		at := slices.IndexFunc(words, ofCmd.MatchString)
		return at >= 0 && all(words[at:])
	case name == "powershell" || name == "pwsh":
		return powerShellCode(name, words)
	case whole.MatchString(name):
		if name == "wsl" && slices.ContainsFunc(words, func(w string) bool { return w == "-e" || w == "--exec" }) {
			return false
		}
		return (started || name == "ssh" || name == "wsl") && all(words)
	}
	for _, o := range wrappers {
		if !started || !o.name.MatchString(name) {
			continue
		}
		for n := 0; n < len(words); n++ {
			word := words[n]
			flag := strings.HasPrefix(word, "-")
			if o.other != nil && o.other.MatchString(word) {
				n++
				continue
			}
			if o.script.MatchString(word) && all(words[n+1:min(n+2, len(words))]) || flag && has(word) {
				return true
			}
			if o.ends && !flag && !strings.Contains(word, "=") && word != "exec" {
				break
			}
		}
	}
	for _, l := range languages {
		if !l.name.MatchString(name) {
			continue
		}
		given, maybe, before := false, false, "" // a script was there, or could have been
		for n := 0; n < len(words); n++ {
			word := words[n]
			next := n+1 < len(words) && has(words[n+1])
			switch {
			case l.script.MatchString(word):
				if next {
					return true
				}
				given = true
				n++
			case word == "-m": // a module, and the rest is for that
				return next
			case word == "-v" && strings.HasSuffix(name, "awk"): // a value
				n++
			case l.other.MatchString(word):
				if next {
					return true
				}
				n++
			case strings.HasPrefix(word, "-") && word != "--" && word != "-":
				if has(word) {
					return true
				}
				before = word
				continue
			case (word == "eval" || word == "exec") && (name == "deno" || name == "bun"):
				return all(words[n:])
			case word == "--":
			case has(word):
				return !given && !maybe
			case strings.HasPrefix(before, "--") && !onOff.MatchString(before) && !strings.Contains(before, "=") && !strings.ContainsAny(word, `/\`) && !named.MatchString(word): // it can be the value of that
				maybe = true
			default: // the script, and what comes after it is for that
				return false
			}
			before = ""
		}
	}
	return false
}

// shellCode is about bash and others like it: with -c anywhere in front, the first word that is no flag is the script.
func shellCode(words []string, value bool) bool {
	inline := false
	for n := 0; n < len(words); n++ {
		word := words[n]
		has := strings.Contains(word, AWord)
		switch {
		case word == "--" || word == "-":
		case word == "--rcfile" || word == "--init-file" || word == "--config" || word == "--env-config":
			n++
		case word == "--command" || word == "--commands":
			inline = true
		case strings.HasPrefix(word, "--"):
			if has && !value {
				return true
			}
		case len(word) > 1 && (word[0] == '-' || word[0] == '+'):
			if has && !value {
				return true
			}
			inline = inline || word[0] == '-' && strings.Contains(word, "c")
			if strings.ContainsAny(word[len(word)-1:], "oO") {
				n++
			}
		default:
			return has && (inline || !value)
		}
	}
	return false
}

func powerShellCode(name string, words []string) bool {
	has := func(words []string) bool {
		return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(word, AWord) })
	}
	for n := 0; n < len(words); n++ {
		word := words[n]
		next := words[min(n+1, len(words)):min(n+2, len(words))]
		switch {
		case aFile.MatchString(word), aText.MatchString(word): // what comes after it is for that
			return has(next)
		case allText.MatchString(word):
			return has(words[n:])
		case withOption.MatchString(word):
			if has(next) {
				return true
			}
			n++
		case strings.HasPrefix(word, "-"):
			if strings.Contains(word, AWord) {
				return true
			}
		case name == "pwsh":
			return has(words[n : n+1])
		default:
			return has(words[n:])
		}
	}
	return false
}
