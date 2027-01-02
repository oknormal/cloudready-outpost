package sandbox

import (
	"bytes"
	"io"
	"strings"
)

const keeperFile = 100 // Its number, also after bwrap

func isPastaNoiseLine(line string) bool {
	return line == "Couldn't get any nameserver address" || strings.HasPrefix(line, "No routable interface for IPv")
}

func stripPastaNoise(text string) string {
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	leading := true
	for _, l := range lines {
		trimmed := strings.TrimRight(l, "\r")
		if leading && (trimmed == "" || isPastaNoiseLine(trimmed)) {
			continue
		}
		leading = false
		kept = append(kept, l)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// pastaFilter passes on what the agent says on stderr, without what pasta says about the network before that.
type pastaFilter struct {
	dst  io.Writer
	buf  []byte
	done bool
}

func (f *pastaFilter) Write(p []byte) (int, error) {
	if f.done {
		return f.dst.Write(p)
	}
	f.buf = append(f.buf, p...)
	for !f.done {
		idx := bytes.IndexByte(f.buf, '\n')
		if idx < 0 {
			// If the partial prefix cannot match any known pasta noise line, or
			// exceeds the maximum noise-line length without a newline, flush immediately.
			partial := string(f.buf)
			if len(f.buf) > 128 ||
				(!strings.HasPrefix("Couldn't get any nameserver address", partial) &&
					!strings.HasPrefix("No routable interface for IPv", partial) &&
					!strings.HasPrefix(partial, "No routable interface for IPv")) {
				f.done = true
				buf := f.buf
				f.buf = nil
				if _, err := f.dst.Write(buf); err != nil {
					return len(p), err
				}
			}
			break
		}
		line := strings.TrimRight(string(f.buf[:idx]), "\r")
		if isPastaNoiseLine(line) {
			f.buf = f.buf[idx+1:]
			continue
		}
		f.done = true
		if _, err := f.dst.Write(f.buf); err != nil {
			return len(p), err
		}
		f.buf = nil
	}
	return len(p), nil
}
