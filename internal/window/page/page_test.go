package page_test

import (
	_ "embed"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/window"
	"github.com/oknormal/cloudready-outpost/internal/window/page"
)

//go:embed page.html
var source string

func TestAgentSetupWithoutDesktop(t *testing.T) {
	for _, want := range []string{"Outpost machine", "no browser or desktop", "supported headless method", "not a login command"} {
		if !strings.Contains(page.HTML(false), want) {
			t.Errorf("agent setup is missing %q", want)
		}
	}
}

// The names in the page are of other people. Nothing in it could make more than text of them, and nothing in it loads or keeps anything.
func TestPageOnlyShowsText(t *testing.T) {
	for _, never := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "DOMParser", "createContextualFragment", "srcdoc", "eval(", "Function(",
		"fetch(", "XMLHttpRequest", "WebSocket", "EventSource", "import(", "Worker", "localStorage", "sessionStorage", "indexedDB", "document.cookie", "location", "open(",
		"<a ", "'a'", "<iframe", "<img", "<link", "javascript:", ".href", "@import", "onclick="} {
		text := strings.ReplaceAll(source, "    open(o) {", "") // what the program calls
		if strings.Contains(text, never) {
			t.Errorf("the page has %q", never)
		}
	}
	for _, address := range regexp.MustCompile(`(?:https?:)?//[a-z][^\s'"]*\.[^\s'"]*`).FindAllString(source, -1) {
		if address != "http://www.w3.org/2000/svg" {
			t.Errorf("the page has the address %s", address)
		}
	}
	html := page.HTML(false)
	if all := page.HTML(true); strings.Contains(all, "{class}") || strings.Replace(all, `class="apart"`, `class=""`, 1) != html {
		t.Error("the page of the settings is another one")
	}
	policy := regexp.MustCompile(`content="([^"]*)"`).FindStringSubmatch(html)[1]
	if !regexp.MustCompile(`^default-src 'none'; script-src 'sha256-[\w+/]{43}='; style-src 'sha256-[\w+/]{43}='; font-src data:; base-uri 'none'; form-action 'none'$`).MatchString(policy) {
		t.Error(policy)
	}
	if strings.Count(html, "<script") != 1 || strings.Count(html, "<style") != 1 || strings.Contains(html, "{font}") {
		t.Error("the page isn't complete, or has more than one script and one style")
	}
}

// The page and the program name the same things.
func TestPageKnowsAll(t *testing.T) {
	var did []string
	for _, one := range regexp.MustCompile(`\bact\('([a-z-]+)'`).FindAllStringSubmatch(source, -1) {
		did = append(did, one[1])
	}
	did = append(did, string(window.TryAgain), string(window.LogIn), string(window.FinishMove)) // come with their button
	all := []window.Do{window.OpenSite, window.OpenSettings, window.OpenChat, window.OpenPage, window.Stop, window.StopAll, window.Migrate, window.TryAgain, window.LogIn,
		window.Quit, window.Answer, window.ChooseFolder, window.Set, window.Limit, window.SetMemory, window.Rename, window.AddSite, window.AskProducts, window.UndoMove, window.FinishMove, window.Restarts, window.Seen,
		window.UpdateIt, window.CheckNow, window.LookAgain, window.MakeDefault, window.TurnOn, window.TurnOff, window.TestAgent, window.RemoveAgent, window.AddAgent,
		window.PairLook, window.PairChoose, window.PairConnect, window.PairCancel, window.AllowProduct, window.Do("refresh-agents"), window.Do("agent-list"), window.RotateLook, window.DisconnectProduct, window.UpgradeList, window.UpgradeReview}
	for _, do := range all {
		if !slices.Contains(did, string(do)) {
			t.Errorf("the page never asks for %q", do)
		}
	}
	for _, do := range did {
		if !slices.Contains(all, window.Do(do)) {
			t.Errorf("the program doesn't know %q", do)
		}
	}

	seen := map[reflect.Type]bool{}
	var fields func(reflect.Type)
	fields = func(of reflect.Type) {
		for of.Kind() == reflect.Pointer || of.Kind() == reflect.Slice {
			of = of.Elem()
		}
		if of.Kind() != reflect.Struct || seen[of] {
			return
		}
		seen[of] = true
		for i := range of.NumField() {
			name, _, _ := strings.Cut(of.Field(i).Tag.Get("json"), ",")
			// Old protocol readers may still send these; the desktop no longer displays people.
			// Pairing.ProductID is used by the CLI to address a product without putting its name in a command.
			if (of == reflect.TypeFor[window.Settings]() && (name == "users" || name == "own")) ||
				(of == reflect.TypeFor[window.ProductAccess]() && (name == "users" || name == "operator" || name == "grant")) ||
				(of == reflect.TypeFor[window.Pairing]() && name == "productId") {
				continue
			}
			if !regexp.MustCompile(`\.` + name + `\b`).MatchString(source) {
				t.Errorf("the page doesn't show %s.%s", of.Name(), of.Field(i).Name)
			}
			fields(of.Field(i).Type)
		}
	}
	fields(reflect.TypeFor[window.State]())
}

// runs has Node try the script of the page with a small DOM of its own, without a web view.
func runs(t *testing.T, test string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed to run the page")
	}
	if output, err := exec.CommandContext(t.Context(), node, "testdata/"+test).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func TestVersionRowProgress(t *testing.T) { runs(t, "update.mjs") }
func TestAgentsPageFixtures(t *testing.T) { runs(t, "agents.mjs") }
func TestProductSettings(t *testing.T)    { runs(t, "products.mjs") }
func TestCopyProblems(t *testing.T)       { runs(t, "copy-problems.cjs") }
func TestPresses(t *testing.T)            { runs(t, "presses.mjs") }
