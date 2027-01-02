// Package memory keeps the agents of this computer, and all that they start, from using up its memory: a few large tests at once can otherwise freeze the
// whole desktop.
//
// On Linux the kernel does that, with control groups: one for all agents together, and one in it for each. What is over a limit is ended by the kernel, and
// Outpost has it end the largest command, and not the agent. That needs no administrator, but a systemd of the person, which makes a group that Outpost may
// divide. See groups_linux.go. Without that, and on macOS and Windows, there is no such limit for this. Outpost looks each second there, and ends the largest
// command of an agent once it is too late for anything else. What grows faster than that isn't held. Real says which of both it is.
//
// Everywhere, a new agent waits until there is room for it.
//
//	memory.Hook()                        // at the start of main
//	guard := memory.New(program, …)
//	go guard.Run(ctx)
//	place := guard.Enter(start)          // before the program of an agent starts
//	place.Into(cmd)
//	err := cmd.Start()
//	place.Started(cmd)
//	place.Left()
package memory

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	MB = int64(1) << 20
	GB = int64(1) << 30
)

// Limits are for the agents and all that they start, in bytes.
type Limits struct {
	All  int64 `json:"all"`  // of all together. 0 when there is no limit
	Each int64 `json:"each"` // of each of them, until the person allows it more
}

// On says whether there are any.
func (l Limits) On() bool { return l.All > 0 }

const (
	// Least is the smallest limit that somebody can set.
	Least = 500 * MB
	// mostForOthers is what the desktop gets at most of a large computer, and mostEach what one agent can use there before it has to ask.
	mostForOthers = 20 * GB
	mostEach      = 16 * GB
	leastEach     = 3 * GB
)

// Usual is the limit for all agents that fits a computer with so much memory: 2 GB and a quarter stay free for everything else, but at most 20 GB, and never
// more than half. A small computer needs most of that for its desktop, and a large one doesn't need more for being large.
func Usual(total int64) int64 {
	all := total - min(2*GB+total/4, mostForOthers)
	return max(all, total/2) / GB * GB
}

// Of gives the limits with so much for all of them. One agent gets half of it, so that one that runs wild leaves room for the others.
func Of(all int64) Limits {
	return Limits{All: all, Each: min(all, max(all/2, min(leastEach, all/4*3)), mostEach)}
}

// spare is what has to be free on the computer, next to the room for a new agent, before one starts.
func spare(total int64) int64 { return min(max(total/16, GB), 4*GB) }

// last is when it is too late to wait for a limit: with less than this, the whole computer is about to stop.
func last(total int64) int64 { return spare(total) / 2 }

// room is what a new agent needs, until it is known what it uses.
func (l Limits) room() int64 { return min(GB, l.All/8) }

// Text writes a size for people.
func Text(bytes int64) string {
	if bytes < GB*95/100 {
		return fmt.Sprintf("%d MB", max(bytes, 0)/MB)
	}
	return strings.TrimSuffix(strconv.FormatFloat(float64(bytes)/float64(GB), 'f', 1, 64), ".0") + " GB"
}

// Size reads what a person wrote, such as "24", "24 GB" or "800 MB". Without a unit it is GB.
func Size(text string) (int64, error) {
	number, unit := strings.ToUpper(strings.Join(strings.Fields(text), "")), GB
	if rest, is := strings.CutSuffix(number, "MB"); is {
		number, unit = rest, MB
	} else {
		number = strings.TrimSuffix(number, "GB")
	}
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil || n < 1 || n > 1<<20 {
		return 0, errors.New("it has to be a number of GB, such as 24")
	}
	return n * unit, nil
}
