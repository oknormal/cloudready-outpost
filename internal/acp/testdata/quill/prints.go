package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// prints is Quill without a protocol: it takes one message, writes what it says, and ends. Its last word is the message, or with --reads its input.
//
//	quill say TEXT      writes a text
//	quill run COMMAND   runs a command in a shell, and writes what that said
//	quill write F TEXT  writes a file
//	quill knows TEXT    writes whether TEXT was in what it got before the message
//	quill got           writes all that it got
//	quill colours       writes as for a terminal
//	quill lots          writes 30,000 characters, and forever as endless
//	quill never         writes nothing and doesn't end
//	quill quiet, fail   ends without a word, and with an error
//	quill limit FILE    fails with a usage limit, for as long as there is this file
//
// --deaf writes how it is used and not an answer, and --echo what it got.
func prints() {
	text := os.Args[len(os.Args)-1]
	if has("--reads") {
		data, _ := io.ReadAll(os.Stdin)
		if text = string(data); text == "" {
			fmt.Fprintln(os.Stderr, "usage: quill prints --reads < message")
			os.Exit(2)
		}
	}
	if has("--echo") {
		fmt.Println(text)
		return
	}
	if has("--deaf") || strings.HasPrefix(text, "-") {
		fmt.Println("usage: quill prints MESSAGE")
		return
	}
	if _, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".quill", "login")); err != nil {
		fmt.Fprintln(os.Stderr, "Please log in first")
		os.Exit(1)
	}
	if m := regexp.MustCompile(`(?m)^.* The word is (\S+)\.$`).FindStringSubmatch(text); m != nil {
		fmt.Println("\x1b[32mIt is " + m[1] + "\x1b[0m")
		return
	}
	before, message := "", text // of another agent
	const heading = "# The message that you answer now"
	if at := strings.LastIndex(text, heading); at >= 0 {
		before, message = text[:at], text[at+len(heading):]
	}
	for _, l := range strings.Split(message, "\n") {
		l, ok := strings.CutPrefix(l, "quill ")
		if !ok {
			continue
		}
		do, with, _ := strings.Cut(l, " ")
		switch do {
		case "say":
			fmt.Println(with)
		case "run":
			out, err := exec.Command("bash", "-c", with).CombinedOutput()
			fmt.Printf("[%s] %v\n", strings.TrimSpace(string(out)), err)
		case "write":
			file, text, _ := strings.Cut(with, " ")
			fmt.Printf("[wrote] %v\n", os.WriteFile(file, []byte(text), 0o600))
		case "knows":
			fmt.Println("knows:", strings.Contains(before, with))
		case "got":
			fmt.Println(text)
		case "colours":
			fmt.Print("\x1b]0;Quill\x07\x1b[1mBold\x1b[0m\n10%\r50%\rDone \xff\x00\n")
		case "lots":
			fmt.Print("START ", strings.Repeat("All of this is an answer. ", 1200))
		case "endless":
			for {
				fmt.Print(strings.Repeat("All of this is an answer. ", 1200))
			}
		case "never":
			exec.Command("bash", "-c", "sleep 300 && echo later > later").Run()
			time.Sleep(time.Hour)
		case "quiet":
			fmt.Fprintln(os.Stderr, "I have nothing to say")
		case "fail":
			fmt.Fprintln(os.Stderr, "The model is busy")
			os.Exit(1)
		case "limit":
			if _, err := os.Stat(with); err == nil {
				fmt.Fprintln(os.Stderr, "Error: you have reached your usage limit")
				os.Exit(1)
			}
		}
	}
}
