package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestStoreAtomicPersistencePermissionsAndNestedParentDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	// Deeply nested missing parent directory must be created automatically.
	s := Store{Folder: filepath.Join(home, "nested", "a", "b", "outpost")}

	saved, err := s.Change(func(now *Settings) error {
		now.AgentLimit = 9
		now.Permissions.Deploy = protocol.Never
		return nil
	})
	if err != nil {
		t.Fatalf("Change on missing nested parent failed: %v", err)
	}
	if saved.AgentLimit != 9 || saved.Permissions.Deploy != protocol.Never {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}

	if err := s.LogIn("gc_test_credential_value"); err != nil {
		t.Fatalf("LogIn failed: %v", err)
	}

	// Verify directory/file permissions on Unix and zero leftover .new-* temp files.
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(s.Folder); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("store folder mode = %v, err = %v; want 0700", info, err)
		}
		for _, file := range []string{s.File(), s.kinds(), s.credential()} {
			info, err := os.Stat(file)
			if err != nil {
				t.Fatalf("stat %s: %v", file, err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %o, want 0600", file, info.Mode().Perm())
			}
		}
	}
	leftovers, _ := filepath.Glob(filepath.Join(s.Folder, private.Unfinished+"*"))
	if len(leftovers) != 0 {
		t.Fatalf("leftover temp files after atomic writes: %v", leftovers)
	}
}

func TestStoreConcurrentReadsAndWritesUnderRace(t *testing.T) {
	s := store(t)
	if _, err := s.Change(func(now *Settings) error {
		now.AgentLimit = 2
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	const writers = 6
	const iters = 15
	var wg sync.WaitGroup

	// Concurrent writers updating websites (must serialize with zero lost updates).
	for w := range writers {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range iters {
				host := fmt.Sprintf("w%d-i%d.example.org", w, i)
				err := private.ErrLocked
				for errors.Is(err, private.ErrLocked) { // a busy computer can take longer than one waits
					_, err = s.Change(func(now *Settings) error {
						_, err := now.AddWebsite(host)
						return err
					})
				}
				if err != nil {
					t.Errorf("concurrent Change(%s) failed: %v", host, err)
				}
			}
		}()
	}

	// Concurrent readers loading settings, kinds, and website allowlist.
	allows := s.Allows()
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iters * 2 {
				got, err := s.Load()
				if err != nil {
					t.Errorf("concurrent Load saw error: %v", err)
					return
				}
				if got.AgentLimit != 2 || got.Version != version {
					t.Errorf("concurrent Load saw corrupt state: %+v", got)
					return
				}
				if _, err := s.Kinds(); err != nil {
					t.Errorf("concurrent Kinds saw error: %v", err)
					return
				}
				_ = allows("github.com")
			}
		}()
	}
	wg.Wait()

	final, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	for w := range writers {
		for i := range iters {
			host := fmt.Sprintf("w%d-i%d.example.org", w, i)
			if !allows(host) {
				t.Fatalf("lost concurrent update for %s (total websites=%d)", host, len(final.Websites))
			}
		}
	}
}

func TestStoreCorruptAndTruncatedJSONNeverClobberedOrDefaulted(t *testing.T) {
	s := store(t)
	if _, err := s.Change(func(now *Settings) error {
		now.AgentLimit = 7
		now.Permissions.Commands = protocol.Never
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Corrupt settings.json (truncated JSON) must return an error, never Defaults,
	// and Change must refuse to overwrite it.
	if err := private.Write(s.File(), []byte(`{"version":4,"permissions":{"commands":"nev`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil || errors.Is(err, ErrNone) {
		t.Fatalf("expected broken settings error, got %v", err)
	}
	if _, err := s.Change(func(now *Settings) error { now.AgentLimit = 3; return nil }); err == nil {
		t.Fatal("Change overwrote truncated settings.json")
	}
	raw, _ := os.ReadFile(s.File())
	if !strings.HasPrefix(string(raw), `{"version":4,"permissions":{"commands":"nev`) {
		t.Fatalf("corrupt file was modified by failed Change: %q", string(raw))
	}

	// Corrupt agents.json must fail Kinds() and ChangeKinds().
	if err := private.Write(s.kinds(), []byte(`{"version":1,"agents":[{`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Kinds(); err == nil {
		t.Fatal("expected error reading truncated agents.json")
	}
	if _, err := s.ChangeKinds(func(all []Kind) ([]Kind, error) { return all, nil }); err == nil {
		t.Fatal("ChangeKinds overwrote truncated agents.json")
	}

	// Corrupt product-credentials must fail ProductBindings() without silently succeeding.
	if err := private.Write(s.productCredentialFile(), []byte(`{"installation":"x","products":{`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProductBindings(); err == nil {
		t.Fatal("expected error reading truncated product-credentials")
	}
}

func TestStoreFailedWritesNeverClobberExistingValidStore(t *testing.T) {
	s := store(t)
	if _, err := s.Change(func(now *Settings) error {
		now.AgentLimit = 8
		now.Permissions.Edit = protocol.Ask
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	validBefore, err := os.ReadFile(s.File())
	if err != nil {
		t.Fatal(err)
	}

	// 1. Callback returning an error leaves existing store intact.
	if _, err := s.Change(func(now *Settings) error {
		now.AgentLimit = 3
		return errors.New("boom")
	}); err == nil {
		t.Fatal("expected callback error")
	}

	// 2. Validation error leaves existing store intact.
	if _, err := s.Change(func(now *Settings) error {
		now.AgentLimit = 99999
		return nil
	}); err == nil {
		t.Fatal("expected validation error")
	}

	// 3. Direct private.Write failure when parent dir is read-only (Unix, non-root)
	// leaves existing valid file intact and cleans up temp files.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		roDir := filepath.Join(t.TempDir(), "ro")
		if err := os.Mkdir(roDir, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(roDir, "settings.json")
		if err := private.Write(target, validBefore); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(roDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(roDir, 0o700) })

		if err := private.Write(target, []byte(`{"broken":true}`)); err == nil {
			t.Fatal("expected error writing into read-only directory")
		}
		after, err := os.ReadFile(target)
		if err != nil || string(after) != string(validBefore) {
			t.Fatalf("existing file was clobbered on read-only write failure: err=%v", err)
		}
		leftovers, _ := filepath.Glob(filepath.Join(roDir, private.Unfinished+"*"))
		if len(leftovers) != 0 {
			t.Fatalf("temp file leaked on failed write: %v", leftovers)
		}

		// Missing parent directory inside read-only parent must fail Store.Change cleanly.
		roStore := Store{Folder: filepath.Join(roDir, "child")}
		if _, err := roStore.Change(func(*Settings) error { return nil }); err == nil {
			t.Fatal("expected error creating store inside read-only parent")
		}
	}

	// 4. Verify original valid store is completely unchanged.
	validAfter, err := os.ReadFile(s.File())
	if err != nil || string(validAfter) != string(validBefore) {
		t.Fatalf("valid settings file changed after failed writes: err=%v", err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(s.Folder, private.Unfinished+"*"))
	if len(leftovers) != 0 {
		t.Fatalf("temp files leaked in store folder: %v", leftovers)
	}
}
