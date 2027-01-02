// Package update keeps Outpost up to date. It looks for a new release about once a day, has its files checked, and has them ready. When no agent works, Outpost
// ends, and a Keeper tries the new version and only then puts it in the place of this one: see keep.go.
//
// It does nothing unless the person said that it may, or presses it. When something can't be checked, nothing is installed. By itself it only takes a release
// that has been out for newest.Rests. When the person has it check, it also finds a younger one, which is only installed when they say so.
package update

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/newest"
	"github.com/oknormal/cloudready-outpost/internal/private"
)

// Kind is where an Outpost is with its updates.
type Kind string

const (
	// Current: there is no newer version, as far as it knows.
	Current Kind = "current"
	// Soon: there is one, and it is about to be fetched, or to be installed.
	Soon Kind = "soon"
	// Waiting: it is here and was checked, and only waits until no agent works.
	Waiting Kind = "waiting"
	// Off: the person doesn't want that it updates itself, or wasn't asked yet.
	Off Kind = "off"
	// Cannot: this Outpost can't update itself. Why says it.
	Cannot Kind = "cannot"
	// Failed: the new version couldn't be fetched or checked, or didn't start here. Why says it.
	Failed Kind = "failed"
)

// Check is what came of the last look for a newer version, as far as there is something to say about it.
type Check string

const (
	// Checking: it looks right now.
	Checking Check = "checking"
	// None and Unknown are only for a look that the person wanted: there is no newer version, or that couldn't be seen.
	None    Check = "none"
	Unknown Check = "unknown"
)

// State is what people see of it. CloudReady only hears of Kind, Latest and Since.
type State struct {
	Version string `json:"version"`
	Kind    Kind   `json:"kind"`
	// Latest is the newer version, or empty. Since is when it became available to this Outpost: when it first saw a release that is newer than its own and that
	// has been out for newest.Rests. Another release after that doesn't change it. Days is how many days that is ago.
	Latest string    `json:"latest"`
	Since  time.Time `json:"since"`
	Days   int       `json:"days"`
	Why    string    `json:"why"`
	// Looked says that it knows whether there is a newer one.
	Looked bool `json:"looked"`
	// Young is a version after Latest that hasn't been out for newest.Rests, once the person had it checked. YoungWhy is why it couldn't be installed.
	Young    string `json:"young"`
	YoungWhy string `json:"youngWhy"`
	Check    Check  `json:"check"`
	// Installing is the version that the person said yes to, until it runs or can't be installed.
	Installing string   `json:"installing"`
	Progress   Progress `json:"progress"`
}

// Offer is the version that the person can have now, or nothing.
func (s State) Offer() string { return first(s.Young, s.Latest) }

// Record is what is kept about it, in a file of its own beside the settings.
type Record struct {
	Own    string    `json:"own"` // the version that wrote this. Most of it is about that one
	Looked time.Time `json:"looked"`
	Next   time.Time `json:"next"` // when it looks again
	Latest string    `json:"latest"`
	Since  time.Time `json:"since"`
	// Young is that of the State. Nothing installs it but a yes of the person.
	Young string `json:"young"`
	// Ready is what was fetched and checked.
	Ready *Ready `json:"ready"`
	// Try says that a Keeper has to try Ready, and Tried that one began to.
	Try    bool     `json:"try"`
	Tried  bool     `json:"tried"`
	Failed *Failure `json:"failed"`
	// AskedMay says that the person was asked whether Outpost may update itself. Asked is the last time that they were asked to update, and to which version.
	AskedMay     bool      `json:"askedMay"`
	Asked        time.Time `json:"asked"`
	AskedVersion string    `json:"askedVersion"`
}

// Ready are the programs of a new version, in a folder beside the present ones. Sums are their checksums by their names there.
type Ready struct {
	Version string            `json:"version"`
	Folder  string            `json:"folder"`
	Sums    map[string]string `json:"sums"`
}

// Failure is why a version isn't installed. Started says that it was checked, and that the new program didn't work here.
type Failure struct {
	Version string    `json:"version"`
	Started bool      `json:"started"`
	Lost    bool      `json:"lost"` // it couldn't be downloaded
	Times   int       `json:"times"`
	At      time.Time `json:"at"`
	Why     string    `json:"why"`
}

// Read gives the record. One that is missing or broken is a new one: then it is looked for and checked again.
func Read(file string) Record {
	var r Record
	data, err := private.Read(file, 1<<20)
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
	if err != nil {
		return Record{}
	}
	return r
}

func write(file string, r Record) error {
	data, err := json.Marshal(r, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	return private.Write(file, append(data, '\n'))
}

// Host is the Outpost that is updated.
type Host interface {
	// Busy says whether an update would interrupt something, how many agents work now, and how many are here.
	Busy() (busy bool, working, agents int)
	Connected() bool
	// May is whether it may update itself, and whether the person ever said so or not.
	May() (may, said bool)
	SetMay(may bool) error
	// Changed gives a channel that closes when any of that is different.
	Changed() <-chan struct{}
	Show(State)
	// Ask is on the desktop.
	Ask(context.Context, ask.Question) (ask.Answer, error)
	Tell(title, text string)
	Log(format string, values ...any)
	// Restart ends this Outpost, and has a Keeper try the new version.
	Restart()
}

// Times are how long things take. All but Usual are for tests.
type Times struct {
	Tick time.Duration // how often it looks at the clock
	// Look and Spread: it looks for a new version again after Look, and up to Spread more. First is up to when it does so the first time, and Again
	// after how long when that didn't work.
	Look, Spread, First, Again time.Duration
	Quiet                      time.Duration // how long no agent has to work
	Settled                    time.Duration // from when on it is said that it waits for that
	Fresh                      time.Duration // how old what it knows of releases can be when it installs one
	Ask                        time.Duration // out of date for that long, the person is asked
	AskAgain                   time.Duration
	Retry                      time.Duration // after a check failed, or a version that didn't start. After a lost download it begins with Again
}

const day = 24 * time.Hour

var Usual = Times{Tick: 30 * time.Second, Look: 20 * time.Hour, Spread: 8 * time.Hour, First: 20 * time.Minute, Again: time.Hour, Quiet: 2 * time.Minute, Settled: 10 * time.Minute,
	Fresh: time.Hour, Ask: 3 * day, AskAgain: 7 * day, Retry: 20 * time.Hour}

// tries is how often a version is tried that didn't start here. After that only the person can have it tried.
const tries = 3

// Updater is there while Outpost runs.
type Updater struct {
	Version string
	Program string // where Outpost is installed
	File    string // the Record
	Host    Host
	Times   Times
	Find    func(ctx context.Context, own string, now time.Time) (rested, latest string, err error) // see newest.Find
	Get     func(ctx context.Context, version, folder string, window bool) (map[string]string, error)
	// Cannot is why this Outpost can't update itself, or empty. See Why.
	Cannot string
	Now    func() time.Time

	pressed  chan press
	checks   chan chan struct{} // each is closed once that is known
	over     chan struct{}      // Run has ended
	record   Record
	began    time.Time
	idle     time.Time // since when no agent works, or zero
	now      bool      // the person wants it now, and said yes to agreed
	agreed   string    // empty for the one that is offered
	wants    bool      // the person pressed Update, and has to be asked
	nobody   time.Time // when nobody could be asked
	asked    time.Time // when it asked GitHub last
	looks    bool      // it does so right now
	came     Check     // None or Unknown
	waiting  []chan struct{}
	got      chan got
	progress chan Progress
	activity Progress
	getting  bool
	answered chan func()
	asking   bool
	ended    bool
}

type got struct {
	version string
	ready   *Ready
	err     error
}

type press struct {
	agreed  bool
	version string
}

// New needs all fields that others can see, but Now.
func New(u Updater) *Updater {
	if u.Now == nil {
		u.Now = func() time.Time { return time.Now().Round(0) } // Round takes away the clock that stands still while the computer sleeps
	}
	u.pressed, u.got, u.answered = make(chan press, 4), make(chan got, 1), make(chan func(), 1)
	u.progress = make(chan Progress, 1)
	u.checks, u.over = make(chan chan struct{}), make(chan struct{})
	return &u
}

// Press is the button "Update". With agreed, the person has already said yes to this version and to what it interrupts. Otherwise they are asked. The version can
// be empty for the one that is offered.
func (u *Updater) Press(agreed bool, version string) {
	select {
	case u.pressed <- press{agreed, version}:
	default:
	}
}

// CheckTakes is how long Check can take: GitHub can be asked already, and then it is asked once more.
const CheckTakes = 65 * time.Second

// Check is the button "Check now". It looks for a newer version right away, also for one that came out today, and installs nothing. It comes back when the State
// says what came of it. Whoever calls it while it looks gets the same answer.
func (u *Updater) Check() {
	end := time.After(CheckTakes)
	known := make(chan struct{})
	select {
	case u.checks <- known:
	case <-u.over:
		return
	case <-end:
		return
	}
	select {
	case <-known:
	case <-u.over:
	case <-end:
	}
}

// Run works until ctx ends.
func (u *Updater) Run(ctx context.Context) {
	ctx, stop := context.WithCancel(ctx)
	defer func() { // a question goes away with it, and a download that isn't complete too
		stop()
		if u.asking {
			<-u.answered
		}
		if u.getting {
			<-u.got
		}
		close(u.over)
	}()
	u.record, u.began = Read(u.File), u.Now()
	if own := u.record; own.Own != u.Version {
		u.record = Record{Own: u.Version, AskedMay: own.AskedMay}
		if own.Failed != nil && newest.Newer(own.Failed.Version, u.Version) {
			u.record.Failed = own.Failed
		}
	}
	if u.record.Next.IsZero() || u.record.Next.Before(u.began) || u.record.Next.After(u.began.Add(u.Times.Look+u.Times.Spread)) {
		u.record.Next = u.began.Add(some(u.Times.First))
	}
	u.record.Try, u.record.Tried = false, false
	u.save()
	for ctx.Err() == nil && !u.ended {
		changed := u.Host.Changed()
		u.step(ctx)
		if u.ended {
			return
		}
		select {
		case <-ctx.Done():
		case <-changed:
		case <-time.After(u.Times.Tick):
		case p := <-u.progress:
			if u.getting {
				u.activity = p
			}
		case g := <-u.got:
			u.getting = false
			u.activity = Progress{}
			// Discard the last notification before another download can begin.
			select {
			case <-u.progress:
			default:
			}
			u.has(ctx, g)
		case do := <-u.answered:
			u.asking = false
			do()
		case p := <-u.pressed:
			if p.agreed {
				u.agree(p.version)
			}
			u.wants = !p.agreed
		case known := <-u.checks:
			u.waiting = append(u.waiting, known)
		}
	}
}

func (u *Updater) agree(version string) { u.now, u.agreed = true, version }

// offer is that of the State.
func (u *Updater) offer() string { return first(u.record.Young, u.record.Latest) }

func some(most time.Duration) time.Duration { return time.Duration(rand.Int64N(int64(most) + 1)) }

func (u *Updater) save() {
	if err := write(u.File, u.record); err != nil {
		u.Host.Log("What is known about updates couldn't be saved: %v", err)
	}
}

// step does what is due.
func (u *Updater) step(ctx context.Context) {
	now := u.Now()
	busy, _, _ := u.Host.Busy()
	if busy {
		u.idle = time.Time{}
	} else if u.idle.IsZero() {
		u.idle = now
	}
	if newest.FromSource(u.Version) {
		u.now, u.wants = false, false
		u.Host.Show(u.state(now))
		u.known()
		return
	}
	may, said := u.Host.May()
	r := &u.record
	if r.Next.After(now.Add(u.Times.Look + u.Times.Spread)) { // the clock was wrong, and was set back
		r.Next = now
	}
	byHand := len(u.waiting) > 0
	if byHand && !u.now { // while it updates, there is nothing to look for
		u.look(ctx, now, true)
	}
	if !now.Before(r.Next) || (u.now || u.wants) && now.Sub(r.Looked) > u.Times.Fresh {
		if !u.look(ctx, now, false) && (u.now || u.wants) {
			u.now, u.wants = false, false
			u.Host.Tell("Outpost wasn’t updated", "It couldn’t reach github.com. Try again later.")
		}
	}
	if ctx.Err() != nil {
		return
	}
	if u.offer() == "" || u.Cannot != "" {
		if u.now || u.wants {
			u.Host.Tell("Outpost wasn’t updated", first(u.Cannot, "There is no newer version than "+u.Version+"."))
		}
		u.now, u.wants = false, false
	} else {
		if u.now && (u.agreed == "" || u.agreed != r.Latest && u.agreed != r.Young) { // another one came, or it was taken back
			if newest.Newer(r.Latest, u.agreed) {
				u.agreed = r.Latest
			} else {
				u.agreed = u.offer()
			}
		}
		u.install(ctx, now, may)
	}
	if !u.ended {
		u.ask(ctx, now, may, said)
		u.Host.Show(u.state(now))
	}
	if byHand {
		u.known()
	}
}

// known answers all that wait for a Check, also those that came while it looked.
func (u *Updater) known() {
	for {
		select {
		case one := <-u.checks:
			u.waiting = append(u.waiting, one)
			continue
		default:
		}
		break
	}
	for _, one := range u.waiting {
		close(one)
	}
	u.waiting = nil
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// look asks which releases there are. byHand is a Check: it also finds one that is younger than newest.Rests, and leaves it to the others when they come, unless one
// is due anyway.
func (u *Updater) look(ctx context.Context, now time.Time, byHand bool) bool {
	r := &u.record
	next := !byHand || !now.Before(r.Next)
	u.asked, u.looks, u.came = now, true, ""
	u.Host.Show(u.state(now))
	latest, youngest, err := u.Find(ctx, u.Version, now)
	u.looks = false
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		if byHand {
			u.came = Unknown
		}
		if next {
			r.Next = now.Add(u.Times.Again + some(u.Times.Again))
			u.save()
		}
		u.Host.Log("It couldn't be seen whether there is a newer version: %v", err)
		return false
	}
	r.Looked = now
	if next {
		r.Next = now.Add(u.Times.Look + some(u.Times.Spread))
	}
	if latest != r.Latest {
		if latest != "" {
			u.Host.Log("There is a newer version: %s", latest)
		}
		r.Latest = latest
	}
	young := ""
	if (byHand || r.Young != "") && youngest != latest { // what a Check found stays for as long as it is there
		young = youngest
	}
	if young != r.Young {
		if young != "" {
			u.Host.Log("There is a newer version that hasn't been out for a day: %s", young)
		}
		r.Young = young
	}
	if byHand && u.offer() == "" {
		u.came = None
	}
	switch {
	case latest == "":
		r.Since = time.Time{}
	case r.Since.IsZero():
		r.Since = now
	}
	if r.Ready != nil && r.Ready.Version != latest && r.Ready.Version != young { // there is a newer one by now, or it was taken back
		remove(r.Ready.Folder)
		r.Ready = nil
	}
	u.save()
	return true
}

// install has the new version ready, and installs it when that interrupts nothing or the person wants it now. Only then it can be Young.
func (u *Updater) install(ctx context.Context, now time.Time, may bool) {
	r := &u.record
	version := r.Latest
	if u.now {
		version = u.agreed
	}
	if version == "" || !may && !u.now || u.getting {
		return
	}
	if f := r.Failed; f != nil && f.Version == version && !u.now && (now.Sub(f.At) < u.rest(f) || f.Started && f.Times >= tries) {
		return
	}
	if r.Ready != nil && r.Ready.Version != version {
		remove(r.Ready.Folder)
		r.Ready = nil
	}
	if r.Ready == nil {
		u.getting = true
		u.activity = Progress{Phase: "downloading"}
		go func() { // it can take minutes
			ready, err := u.fetch(ctx, version)
			u.got <- got{version, ready, err}
		}()
		return
	}
	if !u.now && (u.idle.IsZero() || now.Sub(u.idle) < u.Times.Quiet) {
		return
	}
	if !u.Host.Connected() { // or nobody could tell whether the new one works
		if u.now {
			u.now = false
			u.Host.Tell("Outpost wasn’t updated", "It isn’t connected to CloudReady now. Try again when it is.")
		}
		return
	}
	if now.Sub(r.Looked) > u.Times.Fresh { // it can have been taken back
		if now.Sub(u.asked) >= u.Times.Fresh {
			r.Next = now
		}
		return
	}
	if busy, _, _ := u.Host.Busy(); busy && !u.now {
		return
	}
	if !there(*r.Ready) { // it was changed since it was checked, so it is fetched again
		remove(r.Ready.Folder)
		r.Ready = nil
		return
	}
	r.Try, r.Tried = true, false
	if err := write(u.File, *r); err != nil {
		r.Try = false
		u.Host.Log("Outpost can't be updated: %v", err)
		if u.now {
			u.now = false
			u.Host.Tell("Outpost wasn’t updated", "Its settings can’t be written.")
		}
		return
	}
	u.Host.Log("Updating from %s to %s", u.Version, r.Ready.Version)
	u.activity = Progress{Phase: "installing"}
	u.Host.Show(u.state(now))
	u.ended = true
	u.Host.Restart()
}

// rest is how long it waits after a failure. After a lost download that is short at first: mostly the network was only away for a moment, as when a laptop is closed.
func (u *Updater) rest(f *Failure) time.Duration {
	if !f.Lost || f.Times > 10 {
		return u.Times.Retry
	}
	return min(u.Times.Again<<(f.Times-1), u.Times.Retry)
}

func (u *Updater) fetch(ctx context.Context, version string) (*Ready, error) {
	folder := filepath.Join(filepath.Dir(u.Program), prefix+version)
	if err := remove(folder); err != nil {
		return nil, err
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		return nil, err
	}
	_, err := os.Stat(filepath.Join(filepath.Dir(u.Program), windowProgram))
	window := runtime.GOOS == "linux" && err == nil
	u.Host.Log("Fetching version %s, and checking it", version)
	ctx = context.WithValue(ctx, progressKey{}, func(p Progress) {
		// The download must never wait for the desktop. Keep only the newest sample.
		select {
		case <-u.progress:
		default:
		}
		select {
		case u.progress <- p:
		default:
		}
	})
	sums, err := u.Get(ctx, version, folder, window)
	remove(filepath.Join(folder, "gh"))
	if err != nil {
		remove(folder)
		return nil, err
	}
	return &Ready{version, folder, sums}, nil
}

// has is when that came to an end.
func (u *Updater) has(ctx context.Context, g got) {
	r, now := &u.record, u.Now()
	if ctx.Err() != nil {
		return
	}
	if g.err == nil {
		u.Host.Log("Version %s is ready. Its checksum and its attestation are right", g.ready.Version)
		r.Ready = g.ready
		if r.Failed != nil && r.Failed.Version == g.version && !r.Failed.Started {
			r.Failed = nil
		}
		u.save()
		return
	}
	why := "couldn’t be downloaded, so it wasn’t installed."
	switch {
	case errors.Is(g.err, ErrRefused):
		why = "didn’t pass the check that it comes from CloudReady, so it wasn’t installed."
	case errors.Is(g.err, ErrUnchecked):
		why = "couldn’t be checked, so it wasn’t installed. That needs github.com and sigstore.dev."
	}
	u.Host.Log("Version %s isn't installed: %v", g.version, g.err)
	r.Failed = failed(r.Failed, g.version, "Version "+g.version+" "+why, false, now)
	r.Failed.Lost = !errors.Is(g.err, ErrRefused) && !errors.Is(g.err, ErrUnchecked) // a network that blocks the check would have it downloaded again and again
	u.save()
	if u.now && u.agreed == g.version { // and not one that it was fetching by itself
		u.now = false
		u.Host.Tell("Outpost wasn’t updated", r.Failed.Why)
	}
}

func failed(before *Failure, version, why string, started bool, now time.Time) *Failure {
	f := &Failure{Version: version, Started: started, Times: 1, At: now, Why: why}
	if before != nil && before.Version == version && before.Started == started {
		f.Times += before.Times
	}
	return f
}

func (u *Updater) state(now time.Time) State {
	r := u.record
	s := State{Version: u.Version, Kind: Current, Latest: r.Latest, Since: r.Since, Looked: !r.Looked.IsZero(), Why: u.Cannot, Young: r.Young, Check: u.came, Progress: u.activity}
	if u.looks {
		s.Check = Checking
	}
	if u.now {
		s.Installing = u.agreed
	}
	if r.Young != "" && r.Failed != nil && r.Failed.Version == r.Young {
		s.YoungWhy = r.Failed.Why
	}
	may, _ := u.Host.May()
	if r.Latest != "" {
		s.Days = max(0, int(now.Sub(r.Since)/day))
	}
	switch f := r.Failed; {
	case u.Cannot != "":
		s.Kind = Cannot
	case r.Latest == "":
	case f != nil && f.Version == r.Latest:
		s.Kind, s.Why = Failed, f.Why
	case !may:
		s.Kind = Off
	case r.Ready != nil && r.Ready.Version == r.Latest && u.idle.IsZero() && now.Sub(u.began) >= u.Times.Settled:
		s.Kind = Waiting
	default:
		s.Kind = Soon
	}
	return s
}

// ask puts what is due to the person: what they pressed first, then whether it may update itself, and after some days whether to update now.
func (u *Updater) ask(ctx context.Context, now time.Time, may, said bool) {
	r := &u.record
	if u.asking {
		return
	}
	if u.wants {
		u.wants = false
		if u.now { // they said yes already
			return
		}
		version := u.offer()
		u.put(ctx, u.question("Update Outpost?", version), func(a ask.Answer, err error) {
			if a == ask.Yes {
				u.agree(version)
			}
		})
		return
	}
	if u.Cannot != "" || !u.nobody.IsZero() && now.Sub(u.nobody) < u.Times.Again {
		return
	}
	if !said && !r.AskedMay {
		u.put(ctx, MayIt, func(a ask.Answer, err error) {
			if errors.Is(err, ask.ErrNobody) {
				u.nobody = u.Now()
				return
			}
			if ctx.Err() != nil {
				return // nobody closed it
			}
			r.AskedMay = true
			u.save()
			if a == ask.Yes || a == ask.No {
				if err := u.Host.SetMay(a == ask.Yes); err != nil {
					u.Host.Log("Whether Outpost may update itself couldn't be saved: %v", err)
				}
			}
		})
		return
	}
	is := u.state(now).Kind
	if r.Latest == "" || now.Sub(r.Since) < u.Times.Ask || is != Waiting && is != Off {
		return
	}
	if r.AskedVersion == r.Latest && (is == Off || now.Sub(r.Asked) < u.Times.AskAgain) {
		return
	}
	version := r.Latest
	u.put(ctx, u.question("Outpost is out of date", version), func(a ask.Answer, err error) {
		if errors.Is(err, ask.ErrNobody) {
			u.nobody = u.Now()
			return
		}
		if ctx.Err() != nil {
			return
		}
		r.Asked, r.AskedVersion = u.Now(), version
		u.save()
		if a == ask.Yes {
			u.agree(version)
		}
	})
}

func (u *Updater) put(ctx context.Context, q ask.Question, then func(ask.Answer, error)) {
	u.asking = true
	go func() {
		a, err := u.Host.Ask(ctx, q)
		u.answered <- func() { then(a, err) }
	}()
}

// MayIt is asked once: in the setup, or by an Outpost that was here before.
var MayIt = ask.Question{Title: "Should Outpost update itself?", Yes: "Yes, update itself", No: "No",
	Text: "It looks for a new version once a day, checks that it comes from CloudReady, and installs it while no agent works. You can change this in the settings."}

func (u *Updater) question(title, version string) ask.Question {
	_, working, agents := u.Host.Busy()
	return Question(title, u.Version, version, working, agents)
}

// Question asks whether to update now, and says first what that interrupts.
func Question(title, own, latest string, working, agents int) ask.Question {
	text := fmt.Sprintf("Version %s is there, and this is %s. Do you want to update now?", latest, own)
	switch {
	case working == 1:
		text += " 1 agent is working. It is interrupted, and comes back in its chat."
	case working > 1:
		text += fmt.Sprintf(" %d agents are working. They are interrupted, and come back in their chats.", working)
	case agents > 0:
		text += " Agents that run here are interrupted, and come back in their chats."
	}
	return ask.Question{Title: title, Text: text, Yes: "Update now", No: "Not now"}
}

// Why says why a program can't be replaced by one that it fetches, or gives nothing.
func Why(version, program string) string {
	if newest.FromSource(version) {
		return "This Outpost was built from its source, so it doesn’t update itself."
	}
	folder := filepath.Dir(program)
	if resolved, err := filepath.EvalSymlinks(program); err == nil && filepath.Dir(resolved) != folder {
		folder = filepath.Dir(resolved)
	}
	const other = "Outpost can’t replace its own program, so it doesn’t update itself."
	if !mine(program) {
		return other
	}
	try, err := os.CreateTemp(folder, prefix+"try-")
	if err != nil {
		return other
	}
	try.Close()
	os.Remove(try.Name())
	return ""
}

// prefix is how the folders of new versions begin, beside the program.
const prefix = ".outpost-"

const windowProgram = "outpost-window"

// there says whether what was fetched is still as it was checked.
func there(r Ready) bool {
	if len(r.Sums) == 0 {
		return false
	}
	for name, sum := range r.Sums {
		if is, err := sumOf(filepath.Join(r.Folder, name)); err != nil || is != sum {
			return false
		}
	}
	return true
}

// remove deletes the folder of a version, and never anything else.
func remove(folder string) error {
	name := filepath.Base(folder)
	if above := filepath.Base(filepath.Dir(folder)); !strings.HasPrefix(name, prefix) && !strings.HasPrefix(above, prefix) {
		return fmt.Errorf("%s isn't one of an update", folder)
	}
	err := os.RemoveAll(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
