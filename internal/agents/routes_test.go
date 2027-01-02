package agents

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// route is a runner that says that it was asked. It can only run agents.
type route struct{ came *[]string }

func (r route) Run(context.Context, Job, Host) error      { *r.came = append(*r.came, "run"); return nil }
func (r route) Told(context.Context, Job) (string, error) { return "told", nil }

// able can do all that a runner can.
type able struct {
	route
	found Found
	err   error
	job   *Job
}

func (a able) Help(context.Context, Job, Host, string) (string, error) { return "helped", nil }
func (a able) Verify(context.Context, Job, Host) error {
	*a.came = append(*a.came, "verify")
	return nil
}
func (a able) Discover(_ context.Context, job Job, _ Host) (protocol.Inventory, error) {
	*a.job = job
	return protocol.Inventory{}, nil
}
func (a able) Test(_ context.Context, job Job, _ func(string)) (Found, error) {
	*a.job = job
	*a.came = append(*a.came, "test "+string(job.Kind.Way))
	return a.found, a.err
}

// An agent goes to the one that talks to it. When there is none, or that can't do something, it says so and nothing else runs in its place.
func TestWhoRunsAnAgent(t *testing.T) {
	var own, other []string
	var seen Job
	k := Kinds{Own: map[string]Runner{"claude-code": able{route: route{&own}, job: &seen}}, Ways: map[settings.Way]Runner{settings.WayACP: route{&other}}}
	ctx := t.Context()
	claude := Job{Kind: settings.Kind{ID: "claude-code", Way: settings.WayOwn}, Policy: &protocol.Policy{}}
	plain := Job{Kind: settings.Kind{ID: "quill", Name: "Quill", Way: settings.WayACP}}
	if err := k.Run(ctx, claude, nil); err != nil || len(other) != 0 || !slices.Equal(own, []string{"run"}) {
		t.Error(err, own, other)
	}
	if said, err := k.Help(ctx, claude, nil, "x"); err != nil || said != "helped" {
		t.Error(said, err)
	}
	if err := k.Verify(ctx, claude, nil); err != nil {
		t.Error(err)
	}
	if _, err := k.Discover(ctx, claude, nil); err != nil || seen.Policy != nil {
		t.Error("a look at the models goes by no policy", err, seen.Policy)
	}
	if err := k.Run(ctx, plain, nil); err != nil || !slices.Equal(other, []string{"run"}) {
		t.Error(err, other)
	}
	var failure *Failure
	if _, err := k.Help(ctx, plain, nil, "x"); !errors.As(err, &failure) {
		t.Error("it can't help", err)
	}
	if err := k.Verify(ctx, plain, nil); !errors.As(err, &failure) {
		t.Error("it can't be checked, which is no yes", err)
	}
	if got, err := k.Discover(ctx, plain, nil); err != nil || got.ModelReason == "" || got.Models == nil {
		t.Error(got, err)
	}
	if _, err := k.Test(ctx, plain, func(string) {}); !errors.As(err, &failure) {
		t.Error(err)
	}
	for _, unknown := range []settings.Kind{{ID: "quill", Way: "later"}, {ID: "codex", Way: settings.WayOwn}, {Way: settings.WayACP}, {}} {
		job := Job{Kind: unknown}
		if err := k.Run(ctx, job, nil); !errors.As(err, &failure) {
			t.Error(unknown, err)
		}
		if _, err := k.Told(ctx, job); !errors.As(err, &failure) {
			t.Error(unknown, err)
		}
	}
	if len(own) != 2 || len(other) != 1 {
		t.Error(own, other)
	}
}

// A new command that doesn't speak the protocol is tried once more in another way, and what either was refused is known after that.
func TestATestInTheOtherWay(t *testing.T) {
	unfit := &Unfit{Said: "usage: quill"}
	for name, c := range map[string]struct {
		kind settings.Kind
		err  error
		want []string
	}{
		"doesn't speak it":  {settings.Kind{ID: "quill", Command: []string{"quill"}, Way: settings.WayACP}, unfit, []string{"test acp", "test replies"}},
		"speaks it":         {settings.Kind{ID: "quill", Command: []string{"quill"}, Way: settings.WayACP}, nil, []string{"test acp"}},
		"failed otherwise":  {settings.Kind{ID: "quill", Command: []string{"quill"}, Way: settings.WayACP}, errors.New("no network"), []string{"test acp"}},
		"was tested before": {settings.Kind{ID: "quill", Command: []string{"quill"}, Way: settings.WayACP, Tested: &settings.Tested{}}, unfit, []string{"test acp"}},
	} {
		var came []string
		var job Job
		k := Kinds{Ways: map[settings.Way]Runner{
			settings.WayACP:     able{route: route{&came}, job: &job, err: c.err, found: Found{Refused: []string{"a.example", "b.example"}}},
			settings.WayReplies: able{route: route{&came}, job: &job, found: Found{Way: settings.WayReplies, Refused: []string{"b.example", "c.example"}}},
		}}
		found, err := k.Test(t.Context(), Job{Kind: c.kind}, func(string) {})
		if !slices.Equal(came, c.want) {
			t.Errorf("%s: %s", name, came)
		}
		again := len(c.want) == 2
		if again && (err != nil || found.Way != settings.WayReplies || len(found.Refused) != 3) || !again && (!errors.Is(err, c.err) || len(found.Refused) != 2) {
			t.Errorf("%s: %+v %v", name, found, err)
		}
	}
}
