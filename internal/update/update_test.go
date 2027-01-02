package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
)

// host is an Outpost that tests change.
type host struct {
	mu        sync.Mutex
	busy      bool
	working   int
	away      bool // not connected
	may       string
	answer    ask.Answer
	empty     bool
	questions []ask.Question
	shown     State
	told      []string
	restarted int
}

func with[T any](h *host, get func() T) T {
	h.mu.Lock()
	defer h.mu.Unlock()
	return get()
}

func (h *host) set(change func()) { h.mu.Lock(); defer h.mu.Unlock(); change() }
func (h *host) Busy() (bool, int, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.busy, h.working, h.working
}
func (h *host) Connected() bool { return with(h, func() bool { return !h.away }) }
func (h *host) May() (bool, bool) {
	is := with(h, func() string { return h.may })
	return is == "on", is != ""
}
func (h *host) SetMay(may bool) error {
	h.set(func() { h.may = map[bool]string{true: "on", false: "off"}[may] })
	return nil
}
func (h *host) Changed() <-chan struct{} { return nil }
func (h *host) Show(s State)             { h.set(func() { h.shown = s }) }
func (h *host) Ask(ctx context.Context, q ask.Question) (ask.Answer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.empty {
		return ask.None, ask.ErrNobody
	}
	h.questions = append(h.questions, q)
	return h.answer, nil
}
func (h *host) Tell(title, text string) { h.set(func() { h.told = append(h.told, title+": "+text) }) }
func (h *host) Log(string, ...any)      {}
func (h *host) Restart()                { h.set(func() { h.restarted++ }) }

type world struct {
	*Updater
	*host
	latest func() (string, error)
	young  string // one that hasn't been out for a day
	looks  int
	slow   time.Duration // how long a look takes
	get    func() error
	gets   int
	over   chan struct{}
}

// start runs an Updater of version 0.6.0 in a bubble, where time is what the test says.
func start(t *testing.T, h *host, change ...func(*world)) *world {
	t.Helper()
	w := &world{host: h, latest: func() (string, error) { return "0.7.0", nil }, get: func() error { return nil }, over: make(chan struct{})}
	folder := t.TempDir()
	program := filepath.Join(folder, name())
	os.WriteFile(program, []byte("0.6.0"), 0o755)
	w.Updater = New(Updater{Version: "0.6.0", Program: program, File: filepath.Join(folder, "update.json"), Host: h, Times: Usual,
		Find: func(context.Context, string, time.Time) (string, string, error) {
			h.set(func() { w.looks++ })
			time.Sleep(with(h, func() time.Duration { return w.slow }))
			rested, err := with(h, func() func() (string, error) { return w.latest })()
			return rested, first(with(h, func() string { return w.young }), rested), err
		},
		Get: func(_ context.Context, version, to string, _ bool) (map[string]string, error) {
			h.set(func() { w.gets++ })
			if err := with(h, func() func() error { return w.get })(); err != nil {
				return nil, err
			}
			file := filepath.Join(to, name())
			if err := os.WriteFile(file, []byte(version), 0o755); err != nil {
				return nil, err
			}
			sum, err := sumOf(file)
			return map[string]string{name(): sum}, err
		}})
	for _, one := range change {
		one(w)
	}
	w.run(t)
	return w
}

func (w *world) run(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	w.over = make(chan struct{})
	go func() { defer close(w.over); w.Run(ctx) }()
	t.Cleanup(func() { stop(); <-w.over })
}

// pass has time go by. What the test did before is there for the Updater after it, and the other way round.
func (w *world) pass(d time.Duration) {
	w.mu.Lock()
	w.mu.Unlock()
	time.Sleep(d)
	synctest.Wait()
}

func TestUpdatesWhenIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on"})
		w.pass(time.Hour)
		if w.restarted != 1 {
			t.Fatalf("restarted %d times, and it is %+v", w.restarted, w.shown)
		}
		r := Read(w.File)
		if !r.Try || r.Tried || r.Ready == nil || r.Ready.Version != "0.7.0" || !there(*r.Ready) {
			t.Errorf("the record is %+v", r)
		}
		if len(w.questions) > 0 {
			t.Errorf("it asked %v", w.questions)
		}
	})
}

func TestWaitsForBusyAgents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on", busy: true, working: 2})
		w.pass(2 * day)
		if w.restarted != 0 || w.shown.Kind != Waiting || w.shown.Latest != "0.7.0" || w.gets != 1 {
			t.Fatalf("restarted %d times, fetched %d times, and it is %+v", w.restarted, w.gets, w.shown)
		}
		if len(w.questions) != 0 {
			t.Errorf("asked before 3 days: %v", w.questions)
		}
		w.pass(day + time.Hour) // 3 days
		if len(w.questions) != 1 || w.questions[0].Title != "Outpost is out of date" || !strings.Contains(w.questions[0].Text, "2 agents are working. They are interrupted, and come back in their chats.") {
			t.Fatalf("asked %+v", w.questions)
		}
		w.pass(6 * day)
		if len(w.questions) != 1 {
			t.Errorf("asked again too soon: %d", len(w.questions))
		}
		if w.shown.Days < 9 || w.restarted != 0 {
			t.Errorf("after 9 days it is %+v, restarted %d", w.shown, w.restarted)
		}
		w.pass(2 * day)
		if len(w.questions) != 2 {
			t.Errorf("asked %d times after 11 days", len(w.questions))
		}
		w.pass(60 * day) // never by itself
		if w.restarted != 0 {
			t.Error("it interrupted agents by itself")
		}
		w.set(func() { w.busy = false })
		w.pass(time.Minute)
		if w.restarted != 0 {
			t.Error("it didn't wait until it was quiet for a while")
		}
		w.pass(25 * time.Hour)
		if w.restarted != 1 {
			t.Error("it didn't update once nobody worked")
		}
	})
}

func TestYesUpdatesBusyAgents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on", busy: true, working: 1, answer: ask.Yes})
		w.pass(2*day + 23*time.Hour)
		if w.restarted != 0 {
			t.Fatal("too soon")
		}
		w.pass(3 * time.Hour)
		if w.restarted != 1 || !strings.Contains(w.questions[0].Text, "1 agent is working. It is interrupted") {
			t.Errorf("restarted %d times after %+v", w.restarted, w.questions)
		}
	})
}

func TestLaterReleasesDontStartAnew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on", busy: true})
		w.pass(2 * day)
		w.latest = func() (string, error) { return "0.8.0", nil }
		w.pass(2 * day)
		if w.shown.Latest != "0.8.0" || w.shown.Days != 3 || w.shown.Kind != Waiting || w.gets != 2 {
			t.Errorf("it is %+v after %d downloads", w.shown, w.gets)
		}
	})
}

func TestOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "off"})
		w.pass(4 * day)
		if w.restarted != 0 || w.gets != 0 || w.shown.Kind != Off || w.shown.Days != 3 {
			t.Fatalf("restarted %d, fetched %d, %+v", w.restarted, w.gets, w.shown)
		}
		if len(w.questions) != 1 || w.questions[0].Title != "Outpost is out of date" {
			t.Errorf("asked %+v", w.questions)
		}
		w.pass(30 * day)
		if len(w.questions) != 1 {
			t.Errorf("asked %d times about one version", len(w.questions))
		}
		w.Press(true, "")
		w.pass(2 * time.Minute)
		if w.restarted != 1 {
			t.Error("pressing it did nothing")
		}
	})
}

func TestAsksOnce(t *testing.T) {
	for _, answer := range []ask.Answer{ask.Yes, ask.No, ask.None} {
		synctest.Test(t, func(t *testing.T) {
			w := start(t, &host{answer: answer, busy: true, away: true})
			w.pass(time.Hour)
			want := map[ask.Answer]string{ask.Yes: "on", ask.No: "off", ask.None: ""}[answer]
			if len(w.questions) != 1 || w.questions[0].Title != MayIt.Title || w.may != want {
				t.Errorf("asked %+v, and may is %q", w.questions, w.may)
			}
			w.pass(day)
			if len(w.questions) != 1 {
				t.Error("asked again")
			}
		})
	}
	synctest.Test(t, func(t *testing.T) { // nobody is there to ask
		w := start(t, &host{empty: true})
		w.pass(10 * day)
		if w.restarted != 0 || w.may != "" || w.gets != 0 {
			t.Error("it did something that nobody allowed")
		}
		w.set(func() { w.empty = false })
		w.pass(2 * time.Hour)
		if len(w.questions) == 0 || w.questions[0].Title != MayIt.Title {
			t.Error("it isn't asked later")
		}
	})
}

func TestPressAsksFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on", busy: true, working: 1, answer: ask.No})
		w.pass(time.Hour)
		w.Press(false, "")
		w.pass(time.Minute)
		if len(w.questions) != 1 || w.restarted != 0 {
			t.Fatalf("asked %+v, restarted %d", w.questions, w.restarted)
		}
		w.set(func() { w.answer = ask.Yes })
		w.Press(false, "")
		w.pass(time.Minute)
		if w.restarted != 1 {
			t.Error("yes did nothing")
		}
	})
}

// Only what was compared and is wrong reads as if somebody had changed it.
func TestItCannotBeChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on"}, func(w *world) {
			w.get = func() error { return fmt.Errorf("the attestation: %w: no network", ErrUnchecked) }
		})
		w.pass(time.Hour)
		if w.restarted != 0 || w.shown.Kind != Failed || w.shown.Why != "Version 0.7.0 couldn’t be checked, so it wasn’t installed. That needs github.com and sigstore.dev." {
			t.Errorf("restarted %d times, %+v", w.restarted, w.shown)
		}
		w.pass(10 * time.Hour)
		if w.gets != 1 {
			t.Errorf("downloaded %d times", w.gets)
		}
	})
}

// A computer that sleeps for most of the day looks as often as others, and so does one whose clock was wrong.
func TestTheClock(t *testing.T) {
	if now := New(Updater{}).Now(); strings.Contains(now.String(), "m=") {
		t.Error("it goes by the clock that stands still while the computer sleeps:", now)
	}
	synctest.Test(t, func(t *testing.T) {
		h, off := &host{may: "on"}, 1000*day
		w := start(t, h, func(w *world) {
			w.latest = func() (string, error) { return "", nil }
			w.Updater.Now = func() time.Time { return time.Now().Round(0).Add(with(h, func() time.Duration { return off })) }
		})
		w.pass(time.Hour)
		h.set(func() { off = 0 })
		w.pass(time.Hour)
		if w.looks != 2 {
			t.Errorf("looked %d times", w.looks)
		}
	})
}

func TestALostDownload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on"}, func(w *world) { w.get = func() error { return errors.New("connection reset by peer") } })
		w.pass(30 * time.Minute)
		if w.gets != 1 || w.shown.Kind != Failed || !strings.Contains(w.shown.Why, "couldn’t be downloaded") {
			t.Fatalf("fetched %d times, %+v", w.gets, w.shown)
		}
		w.set(func() { w.get = func() error { return nil } }) // the network is back
		w.pass(time.Hour)
		if w.gets != 2 || w.restarted != 1 {
			t.Errorf("fetched %d times, restarted %d times, %+v", w.gets, w.restarted, w.shown)
		}
	})
	synctest.Test(t, func(t *testing.T) { // it never comes back
		w := start(t, &host{may: "on"}, func(w *world) { w.get = func() error { return errors.New("connection reset by peer") } })
		w.pass(10 * time.Hour)
		if w.gets != 4 { // after 1, 2 and 4 hours
			t.Errorf("fetched %d times in 10 hours", w.gets)
		}
		w.pass(10 * day)
		if w.gets > 18 {
			t.Errorf("fetched %d times in 10 days", w.gets)
		}
	})
}

func TestFailedCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on"}, func(w *world) { w.get = func() error { return ErrRefused } })
		w.pass(10 * time.Hour)
		if w.gets != 1 || w.restarted != 0 || w.shown.Kind != Failed || !strings.Contains(w.shown.Why, "didn’t pass the check") {
			t.Fatalf("fetched %d times, restarted %d times, %+v", w.gets, w.restarted, w.shown)
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(w.Program), prefix+"*")); len(left) > 0 {
			t.Errorf("left %v", left)
		}
		w.pass(8 * day)
		if len(w.questions) != 0 || w.shown.Kind != Failed {
			t.Errorf("asked %+v about something that can't be installed", w.questions)
		}
		w.get = func() error { return nil }
		w.pass(2 * day)
		if w.restarted != 1 {
			t.Error("it didn't try again")
		}
	})
}

func TestDidntStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := time.Now()
		failure := func(times int) func(*world) {
			return func(w *world) {
				write(w.File, Record{Own: "0.6.0", Looked: at, Next: at.Add(time.Hour), Latest: "0.7.0", Since: at,
					Failed: &Failure{Version: "0.7.0", Started: true, Times: times, At: at, Why: "Version 0.7.0 didn’t start here, so 0.6.0 runs again."}})
			}
		}
		w := start(t, &host{may: "on"}, failure(1))
		w.pass(19 * time.Hour)
		if w.restarted != 0 || w.shown.Kind != Failed {
			t.Errorf("restarted %d, %+v", w.restarted, w.shown)
		}
		w.pass(10 * time.Hour)
		if w.restarted != 1 {
			t.Error("it isn't tried again the next day")
		}
		w = start(t, &host{may: "on"}, failure(3))
		w.pass(30 * day)
		if w.restarted != 0 {
			t.Error("it is tried forever")
		}
		w.latest = func() (string, error) { return "0.7.1", nil }
		w.pass(2 * day)
		if w.restarted != 1 {
			t.Error("the next version isn't tried")
		}
	})
}

func TestTakenBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on", busy: true})
		w.pass(3 * time.Hour)
		w.latest = func() (string, error) { return "", nil }
		w.set(func() { w.busy = false })
		w.pass(day)
		if w.restarted != 0 || w.shown.Kind != Current || w.shown.Latest != "" {
			t.Errorf("restarted %d, %+v", w.restarted, w.shown)
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(w.Program), prefix+"*")); len(left) > 0 {
			t.Errorf("left %v", left)
		}
	})
}

func TestChangedAfterTheCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on", busy: true})
		w.pass(time.Hour)
		os.WriteFile(filepath.Join(filepath.Dir(w.Program), prefix+"0.7.0", name()), []byte("something else"), 0o755)
		w.set(func() { w.busy = false })
		w.pass(3 * time.Hour)
		r := Read(w.File)
		if w.gets != 2 || w.restarted != 1 || r.Ready == nil || !there(*r.Ready) {
			t.Errorf("fetched %d times, restarted %d times, %+v", w.gets, w.restarted, r)
		}
	})
}

func TestNotConnectedOrOffline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on", away: true})
		w.pass(5 * day)
		if w.restarted != 0 || len(w.questions) != 0 {
			t.Errorf("restarted %d, asked %+v", w.restarted, w.questions)
		}
		w = start(t, &host{may: "on"}, func(w *world) { w.latest = func() (string, error) { return "", errors.New("offline") } })
		w.pass(8 * day)
		if w.shown.Kind != Current || w.shown.Looked || w.restarted != 0 {
			t.Errorf("%+v", w.shown)
		}
		w.Press(true, "")
		w.pass(time.Minute)
		if len(w.told) != 1 || !strings.Contains(w.told[0], "couldn’t reach github.com") {
			t.Errorf("told %v", w.told)
		}
	})
}

func none() (string, error) { return "", nil }

// A release of today is found when the person has it checked, and only they can have it installed.
func TestCheckFindsOneOfToday(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on", answer: ask.Yes}, func(w *world) { w.latest, w.young = none, "0.7.0" })
		w.pass(3 * day)
		if w.shown.Offer() != "" || w.gets != 0 || w.restarted != 0 {
			t.Fatalf("it took a young one by itself: %+v", w.shown)
		}
		next, looks := Read(w.File).Next, w.looks
		w.Check()
		if w.shown.Offer() != "0.7.0" || w.shown.Latest != "" || !w.shown.Since.IsZero() || w.shown.Kind != Current || w.shown.Check != "" || w.looks != looks+1 {
			t.Fatalf("after %d more looks: %+v", w.looks-looks, w.shown)
		}
		if !Read(w.File).Next.Equal(next) {
			t.Error("the next look by itself is at another time")
		}
		w.pass(3 * day) // it stays young here for as long as the test says so
		if w.gets != 0 || w.restarted != 0 || len(w.questions) != 0 || w.shown.Young != "0.7.0" {
			t.Fatalf("fetched %d times, restarted %d times, asked %+v: %+v", w.gets, w.restarted, w.questions, w.shown)
		}
		w.Press(false, "")
		w.pass(time.Minute)
		if len(w.questions) != 1 || !strings.Contains(w.questions[0].Text, "Version 0.7.0 is there") || w.restarted != 1 || Read(w.File).Ready.Version != "0.7.0" {
			t.Errorf("asked %+v, restarted %d times", w.questions, w.restarted)
		}
	})
}

// Once it has been out for a day, it is one like all others.
func TestAYoungOneGetsOlder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on"}, func(w *world) { w.latest, w.young = none, "0.7.0" })
		w.pass(time.Hour)
		w.Check()
		w.set(func() { w.latest, w.young = func() (string, error) { return "0.7.0", nil }, "" })
		before := time.Now()
		w.pass(30 * time.Hour)
		r := Read(w.File)
		if w.restarted != 1 || r.Latest != "0.7.0" || r.Young != "" || !r.Since.After(before) {
			t.Errorf("restarted %d times: %+v", w.restarted, r)
		}
	})
}

// What was fetched because the person wanted a young one isn't installed by itself when that didn't work out.
func TestAYoungOneThatIsReady(t *testing.T) {
	for _, latest := range []string{"", "0.7.0"} {
		synctest.Test(t, func(t *testing.T) {
			w := start(t, &host{may: "on", away: true}, func(w *world) { w.latest, w.young = func() (string, error) { return latest, nil }, "0.8.0" })
			w.pass(time.Hour)
			w.Check()
			w.Press(true, "0.8.0")
			w.pass(time.Minute)
			if r := Read(w.File); r.Ready == nil || w.shown.Progress != (Progress{}) || w.shown.Installing != "" || len(w.told) != 1 || !strings.Contains(w.told[0], "isn’t connected") {
				t.Fatalf("%+v, told %v", r, w.told)
			}
			w.set(func() { w.away = false })
			w.pass(5 * day)
			r := Read(w.File)
			if latest == "" && w.restarted != 0 {
				t.Error("a young one was installed by itself")
			}
			if latest != "" && (w.restarted != 1 || r.Ready.Version != latest) {
				t.Errorf("restarted %d times for %+v", w.restarted, r.Ready)
			}
		})
	}
}

// A check beside a version that waits changes nothing about that one.
func TestCheckWhileOneWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on", busy: true}, func(w *world) { w.young = "0.8.0" })
		w.pass(time.Hour)
		since := w.shown.Since
		w.Check()
		if is := w.shown; is.Kind != Waiting || is.Latest != "0.7.0" || !is.Since.Equal(since) || is.Young != "0.8.0" {
			t.Fatalf("%+v", is)
		}
		w.set(func() { w.busy = false })
		w.pass(5 * time.Minute)
		if r := Read(w.File); w.restarted != 1 || r.Ready.Version != "0.7.0" || w.gets != 1 {
			t.Errorf("restarted %d times for %+v", w.restarted, r.Ready)
		}
	})
}

// The person gets the version that they said yes to, also when a younger one was found since they were asked.
func TestYesIsForOneVersion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "off", busy: true}, func(w *world) { w.young = "0.8.0" })
		w.pass(time.Hour)
		w.Check()
		w.Press(true, "0.7.0")
		w.pass(time.Minute)
		if r := Read(w.File); w.restarted != 1 || r.Ready.Version != "0.7.0" {
			t.Errorf("restarted %d times for %+v", w.restarted, r.Ready)
		}
	})
}

func TestCheckFindsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on"}, func(w *world) { w.latest = none })
		w.pass(time.Hour)
		if w.shown.Check != "" {
			t.Errorf("it says something about a check that nobody wanted: %+v", w.shown)
		}
		w.Check()
		if w.shown.Check != None || w.shown.Offer() != "" {
			t.Errorf("%+v", w.shown)
		}
		next := Read(w.File).Next
		w.set(func() { w.latest = func() (string, error) { return "", errors.New("offline") } })
		w.Check()
		if w.shown.Check != Unknown || !Read(w.File).Next.Equal(next) || len(w.told) != 0 {
			t.Errorf("%+v, told %v", w.shown, w.told)
		}
		w.set(func() { w.latest, w.young = none, "0.7.0" })
		w.Check()
		w.set(func() { w.young = "" }) // it was taken back
		w.Check()
		if w.shown.Check != None || w.shown.Young != "" {
			t.Errorf("%+v", w.shown)
		}
	})
}

func TestCheckTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on"}, func(w *world) { w.latest = none })
		w.pass(time.Hour)
		w.set(func() { w.slow = 10 * time.Second })
		looks := w.looks
		var both sync.WaitGroup
		both.Go(w.Check)
		w.pass(time.Second)
		if w.shown.Check != Checking {
			t.Errorf("%+v", w.shown)
		}
		both.Go(w.Check)
		w.pass(time.Minute)
		both.Wait()
		if w.looks != looks+1 || w.shown.Check != None {
			t.Errorf("it looked %d times: %+v", w.looks-looks, w.shown)
		}
	})
}

// While it installs what the person wants, a check looks for nothing else.
func TestCheckWhileItUpdates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "off"}, func(w *world) { w.get = func() error { time.Sleep(time.Minute); return nil } })
		w.pass(time.Hour)
		w.Press(true, "0.7.0")
		w.pass(time.Second)
		looks := w.looks
		w.set(func() { w.young = "0.8.0" })
		w.Check()
		if w.shown.Installing != "0.7.0" || w.looks != looks || w.shown.Young != "" {
			t.Errorf("it looked %d times: %+v", w.looks-looks, w.shown)
		}
		w.pass(2 * time.Minute)
		if w.restarted != 1 || w.gets != 1 || Read(w.File).Ready.Version != "0.7.0" {
			t.Errorf("restarted %d times, fetched %d times", w.restarted, w.gets)
		}
		w.Check() // it has ended, so nobody waits for an answer
	})
}

// A young one goes through the same checks.
func TestAYoungOneIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on"}, func(w *world) { w.latest, w.young, w.get = none, "0.7.0", func() error { return ErrRefused } })
		w.pass(time.Hour)
		w.Check()
		w.Press(true, "0.7.0")
		w.pass(time.Minute)
		if w.restarted != 0 || w.shown.Installing != "" || !strings.Contains(w.shown.YoungWhy, "didn’t pass the check") || len(w.told) != 1 {
			t.Errorf("restarted %d times, told %v: %+v", w.restarted, w.told, w.shown)
		}
	})
}

func TestCheckOfABuildFromSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{may: "on"}, func(w *world) { w.Version, w.Cannot = "0.6.0-dev", "It can’t." })
		w.Check()
		if w.looks != 0 || w.shown.Kind != Cannot {
			t.Errorf("it looked %d times: %+v", w.looks, w.shown)
		}
	})
}

func TestWhy(t *testing.T) {
	folder := t.TempDir()
	program := filepath.Join(folder, "outpost")
	os.WriteFile(program, nil, 0o755)
	if why := Why("0.6.0", program); why != "" {
		t.Error(why)
	}
	if why := Why("0.6.0-dev", program); !strings.Contains(why, "from its source") {
		t.Error(why)
	}
	if why := Why("0.6.0", filepath.Join(folder, "missing")); !strings.Contains(why, "can’t replace its own program") {
		t.Error(why)
	}
	if os.Getuid() > 0 { // neither root nor Windows
		os.Chmod(folder, 0o500)
		defer os.Chmod(folder, 0o700)
		if why := Why("0.6.0", program); !strings.Contains(why, "can’t replace its own program") {
			t.Errorf("a folder that can't be written: %q", why)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		w := start(t, &host{}, func(w *world) { w.Cannot = "It can’t." })
		w.pass(8 * day)
		if w.shown.Kind != Cannot || w.shown.Latest != "0.7.0" || w.gets != 0 || len(w.questions) != 0 {
			t.Errorf("%+v, asked %+v", w.shown, w.questions)
		}
	})
}

func TestUpdateActivityAndFailure(t *testing.T) {
	for _, failure := range []error{nil, errors.New("download interrupted"), ErrRefused} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				downloading, checking := make(chan struct{}), make(chan struct{})
				w := start(t, &host{may: "off"}, func(w *world) {
					original := w.Get
					w.Get = func(ctx context.Context, version, to string, window bool) (map[string]string, error) {
						report(ctx, Progress{Phase: "downloading", File: "program", Downloaded: 4, Total: 8})
						<-downloading
						report(ctx, Progress{Phase: "checking", File: "program"})
						<-checking
						if failure != nil {
							return nil, failure
						}
						return original(ctx, version, to, window)
					}
				})
				w.pass(time.Hour)
				w.Press(true, "0.7.0")
				synctest.Wait()
				if w.shown.Progress != (Progress{Phase: "downloading", File: "program", Downloaded: 4, Total: 8}) {
					t.Fatalf("download state: %+v", w.shown)
				}
				close(downloading)
				synctest.Wait()
				if w.shown.Progress.Phase != "checking" {
					t.Fatalf("check state: %+v", w.shown)
				}
				close(checking)
				synctest.Wait()
				if failure == nil {
					if w.restarted != 1 || w.shown.Progress.Phase != "installing" {
						t.Fatalf("install state: %+v", w.shown)
					}
				} else {
					if w.restarted != 0 || w.shown.Progress != (Progress{}) || w.shown.Installing != "" || w.shown.Kind != Failed {
						t.Fatalf("failure state: %+v", w.shown)
					}
					if _, err := os.Stat(filepath.Join(filepath.Dir(w.Program), prefix+"0.7.0")); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("failed download remains: %v", err)
					}
					failure = nil
					w.Press(true, "0.7.0")
					synctest.Wait()
					if w.restarted != 1 || w.shown.Progress.Phase != "installing" {
						t.Fatalf("retry: %+v", w.shown)
					}
				}
			})
		})
	}
}
