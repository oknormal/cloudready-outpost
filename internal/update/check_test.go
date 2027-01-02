package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// release is a fake of the releases on GitHub, with the files of version 0.7.0.
func release(t *testing.T, files map[string]string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text, ok := files[strings.TrimPrefix(r.URL.Path, "/v0.7.0/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, text)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func good() map[string]string {
	files, sums := map[string]string{"attestations.jsonl": "{}"}, ""
	for _, one := range assets(true) {
		files[one.asset] = "the program " + one.asset
		sums += fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(files[one.asset])), one.asset)
	}
	files["SHA256SUMS"] = sums
	return files
}

func empty(t *testing.T, folder string) {
	t.Helper()
	if left, err := os.ReadDir(folder); err != nil || len(left) > 0 {
		t.Errorf("there is %v, %v", left, err)
	}
}

func TestGet(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("nothing here has a signature of Apple")
	}
	asked := []string{}
	r := Release{Downloads: release(t, good()), Attested: func(_ context.Context, _, file, bundle, tag string) error {
		if _, err := os.Stat(bundle); err != nil {
			t.Error(err)
		}
		asked = append(asked, filepath.Base(file)+" "+tag)
		return nil
	}}
	folder := t.TempDir()
	sums, err := r.Get(t.Context(), "0.7.0", folder, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != len(assets(true)) || len(sums) != len(asked) || !strings.HasSuffix(asked[0], " v0.7.0") {
		t.Errorf("attestations of %v, sums %v", asked, sums)
	}
	if !there(Ready{Version: "0.7.0", Folder: folder, Sums: sums}) {
		t.Error("what it says isn't there")
	}
	os.WriteFile(filepath.Join(folder, name()), []byte("another"), 0o755)
	if there(Ready{Version: "0.7.0", Folder: folder, Sums: sums}) {
		t.Error("a program that was changed after the check counts")
	}
}

func TestGetRefuses(t *testing.T) {
	first := assets(true)[0].asset
	fine := func(context.Context, string, string, string, string) error { return nil }
	for name, one := range map[string]struct {
		change   func(map[string]string)
		attested func(context.Context, string, string, string, string) error
		refused  bool
	}{
		"wrong checksum":       {func(f map[string]string) { f[first] = "another program" }, fine, true},
		"no checksum":          {func(f map[string]string) { f["SHA256SUMS"] = "" }, fine, true},
		"two checksums":        {func(f map[string]string) { f["SHA256SUMS"] += f["SHA256SUMS"] }, fine, true},
		"no checksums at all":  {func(f map[string]string) { delete(f, "SHA256SUMS") }, fine, false},
		"no attestations":      {func(f map[string]string) { delete(f, "attestations.jsonl") }, fine, false},
		"program missing":      {func(f map[string]string) { delete(f, first) }, fine, false},
		"wrong attestation":    {func(map[string]string) {}, func(context.Context, string, string, string, string) error { return ErrRefused }, true},
		"it can't be verified": {func(map[string]string) {}, func(context.Context, string, string, string, string) error { return errors.New("no gh") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			files := good()
			one.change(files)
			folder := t.TempDir()
			sums, err := Release{Downloads: release(t, files), Attested: one.attested}.Get(t.Context(), "0.7.0", folder, true)
			if err == nil || sums != nil {
				t.Fatalf("it gave %v, %v", sums, err)
			}
			if errors.Is(err, ErrRefused) != one.refused {
				t.Errorf("refused is %v: %v", !one.refused, err)
			}
			empty(t, folder)
		})
	}
}

// TestAttested is with the real gh and a real release, so only with a network: OUTPOST_TEST_NETWORK=1.
func TestAttested(t *testing.T) {
	if os.Getenv("OUTPOST_TEST_NETWORK") == "" {
		t.Skip("OUTPOST_TEST_NETWORK isn't set")
	}
	came := t.TempDir()
	file, bundle := filepath.Join(came, "program"), filepath.Join(came, "attestations.jsonl")
	for asset, to := range map[string]string{assets(false)[0].asset: file, "attestations.jsonl": bundle} {
		if _, err := fetch(t.Context(), Downloads+"/v0.5.1/"+asset, to, largestProgram); err != nil {
			t.Fatal(err)
		}
	}
	folder := t.TempDir()
	if err := attestedByGh(t.Context(), folder, file, bundle, "v0.5.1"); err != nil {
		t.Errorf("a real release: %v", err)
	}
	if err := attestedByGh(t.Context(), folder, file, bundle, "v0.5.0"); !errors.Is(err, ErrRefused) {
		t.Errorf("another tag: %v", err)
	}
	broken := filepath.Join(came, "none.jsonl")
	os.WriteFile(broken, nil, 0o600)
	if err := attestedByGh(t.Context(), folder, file, broken, "v0.5.1"); !errors.Is(err, ErrRefused) {
		t.Errorf("no attestation: %v", err)
	}
	f, _ := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("x")
	f.Close()
	if err := attestedByGh(t.Context(), folder, file, bundle, "v0.5.1"); !errors.Is(err, ErrRefused) {
		t.Errorf("a changed program: %v", err)
	}
}

// What gh is asked is what docs/installing.md promises, and nothing of the person's own gh is in it.
func TestWhatGhIsAsked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the gh of this test is a script")
	}
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_HOST", "GH_CONFIG_DIR", "XDG_CONFIG_HOME"} {
		t.Setenv(name, "of-the-person")
	}
	own := t.TempDir()
	gh, said := filepath.Join(own, "gh"), filepath.Join(own, "said")
	if err := os.WriteFile(gh, []byte("#!/bin/sh\n{ printf '%s\\n' \"$@\"; echo ---; /usr/bin/env; } > '"+said+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := verify(t.Context(), gh, own, "/program", "/bundle", "v1.2.3"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(said)
	arguments, environment, _ := strings.Cut(string(data), "---\n")
	if want := []string{"attestation", "verify", "/program", "--repo", "oknormal/cloudready-outpost", "--bundle", "/bundle",
		"--signer-workflow", "oknormal/cloudready-outpost/.github/workflows/release.yml", "--source-ref", "refs/tags/v1.2.3", "--deny-self-hosted-runners"}; !slices.Equal(strings.Fields(arguments), want) {
		t.Errorf("gh was asked %q", arguments)
	}
	if strings.Contains(environment, "of-the-person") || !strings.Contains(environment, "HOME="+own+"\n") {
		t.Errorf("gh got %s", environment)
	}
}

// What gh says is from 2.108.0.
func TestWhatGhSays(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the gh of this test is a script")
	}
	for name, one := range map[string]struct {
		does string
		want error
	}{
		"right":               {"exit 0", nil},
		"another file":        {`echo; echo 'Error: verifying with issuer "sigstore.dev"'; exit 1`, ErrRefused},
		"another tag":         {"echo; echo 'Error: expected SourceRepositoryRef to be refs/tags/v0.5.0, got refs/tags/v0.5.1'; exit 1", ErrRefused},
		"no way to sigstore":  {"echo 'error creating Sigstore verifier: no valid Sigstore verifiers could be initialized' >&2; exit 1", ErrUnchecked},
		"the system ended it": {"kill -9 $$", ErrUnchecked},
		"it takes too long":   {"exec sleep 60", ErrUnchecked},
	} {
		t.Run(name, func(t *testing.T) {
			own := t.TempDir()
			gh := filepath.Join(own, "gh")
			if err := os.WriteFile(gh, []byte("#!/bin/sh\n"+one.does+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if strings.Contains(one.does, "sleep") {
				var done context.CancelFunc
				ctx, done = context.WithTimeout(ctx, 200*time.Millisecond)
				defer done()
			}
			if err := verify(ctx, gh, own, "file", "bundle", "v0.5.0"); !errors.Is(err, one.want) || errors.Is(err, ErrRefused) && one.want != ErrRefused {
				t.Error(err)
			}
		})
	}
	if err := verify(t.Context(), filepath.Join(t.TempDir(), "gh"), t.TempDir(), "file", "bundle", "v0.5.0"); !errors.Is(err, ErrUnchecked) {
		t.Error(err)
	}
}

func TestASilentDownload(t *testing.T) {
	silent = time.Second
	defer func() { silent = time.Minute }()
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pieces := 15
		if r.URL.Path == "/stops" {
			pieces = 1
		}
		if r.URL.Path == "/never" {
			pieces = 0
		}
		for range pieces {
			fmt.Fprint(w, "12345678")
			w.(http.Flusher).Flush()
			time.Sleep(silent / 10)
		}
		if pieces < 15 {
			select {
			case <-r.Context().Done():
			case <-stopped:
			}
		}
	}))
	defer server.Close()
	defer close(stopped)
	for path, want := range map[string]error{"/slow": nil, "/stops": errSilent, "/never": errSilent} {
		file := filepath.Join(t.TempDir(), "program")
		if _, err := fetch(t.Context(), server.URL+path, file, 1000); !errors.Is(err, want) {
			t.Errorf("%s: %v", path, err)
		}
		if _, err := os.Stat(file); (err == nil) != (want == nil) {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestDownloadProgress(t *testing.T) {
	for _, mode := range []string{"known", "unknown", "truncated", "http error", "cancelled", "cancelled during download", "too large"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "http error" {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
				if mode != "unknown" {
					w.Header().Set("Content-Length", "8")
				}
				if mode == "unknown" {
					w.(http.Flusher).Flush()
				}
				fmt.Fprint(w, "1234")
				w.(http.Flusher).Flush()
				if mode == "cancelled during download" {
					<-r.Context().Done()
					return
				}
				if mode != "truncated" {
					fmt.Fprint(w, "5678")
				}
			}))
			defer server.Close()
			var samples []Progress
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx = context.WithValue(ctx, progressKey{}, func(p Progress) {
				samples = append(samples, p)
				if mode == "cancelled during download" && p.Downloaded > 0 {
					cancel()
				}
			})
			if mode == "cancelled" {
				cancel()
			}
			most := int64(100)
			if mode == "too large" {
				most = 4
			}
			_, err := fetch(ctx, server.URL+"/program", filepath.Join(t.TempDir(), "program"), most)
			wantError := mode != "known" && mode != "unknown"
			if (err != nil) != wantError {
				t.Fatalf("error: %v", err)
			}
			if mode == "http error" || mode == "cancelled" {
				if len(samples) != 0 {
					t.Fatalf("progress without download: %+v", samples)
				}
				return
			}
			if len(samples) < 2 {
				t.Fatalf("no byte progress: %+v", samples)
			}
			total := int64(8)
			if mode == "unknown" || mode == "too large" {
				total = 0
			}
			previous := int64(0)
			for _, p := range samples {
				if p.Phase != "downloading" || p.File != "program" || p.Total != total || p.Downloaded < previous {
					t.Fatalf("bad progress: %+v", samples)
				}
				previous = p.Downloaded
			}
			if !wantError && previous != 8 {
				t.Fatalf("downloaded %d", previous)
			}
		})
	}
}
