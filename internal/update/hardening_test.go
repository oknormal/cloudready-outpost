package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestFetchFailureRemovesPartialFile verifies that EOF mid-stream, HTTP 500,
// and timeout/cancellation never leave partial downloaded files behind.
func TestFetchFailureRemovesPartialFile(t *testing.T) {
	modes := []string{"http-500", "eof-mid-stream", "timeout"}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch mode {
				case "http-500":
					http.Error(w, "internal error", http.StatusInternalServerError)
				case "eof-mid-stream":
					w.Header().Set("Content-Length", "1024")
					w.Write([]byte("partial-data"))
					w.(http.Flusher).Flush()
					// Hijack and drop TCP connection mid-stream.
					if hj, ok := w.(http.Hijacker); ok {
						if conn, _, err := hj.Hijack(); err == nil {
							conn.Close()
						}
					}
				case "timeout":
					w.Header().Set("Content-Length", "1024")
					w.Write([]byte("slow"))
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				}
			}))
			defer srv.Close()

			ctx := t.Context()
			if mode == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			dir := t.TempDir()
			dest := filepath.Join(dir, "asset.bin")
			if _, err := fetch(ctx, srv.URL+"/asset.bin", dest, largestProgram); err == nil {
				t.Fatalf("%s: expected fetch error, got nil", mode)
			}
			if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("%s: partial file was left behind at %s (err=%v)", mode, dest, err)
			}
			empty(t, dir)
		})
	}
}

// TestGetMultiAssetAtomicCleanupOnSecondAssetFailure verifies that when the
// second asset fails (HTTP 500, EOF, checksum mismatch), the first verified
// asset is NOT left behind in the staging folder.
func TestGetMultiAssetAtomicCleanupOnSecondAssetFailure(t *testing.T) {
	all := assets(true)
	if len(all) < 2 {
		t.Skip("single-asset platform")
	}
	second := all[1].asset
	fine := func(context.Context, string, string, string, string) error { return nil }

	for _, mode := range []string{"http-500", "checksum-mismatch", "eof-mid-stream"} {
		t.Run(mode, func(t *testing.T) {
			files := good()
			if mode == "checksum-mismatch" {
				files[second] = "corrupted second asset"
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				name := strings.TrimPrefix(r.URL.Path, "/v0.7.0/")
				if name == second {
					if mode == "http-500" {
						http.Error(w, "boom", http.StatusInternalServerError)
						return
					}
					if mode == "eof-mid-stream" {
						w.Header().Set("Content-Length", "4096")
						w.Write([]byte("half"))
						w.(http.Flusher).Flush()
						if hj, ok := w.(http.Hijacker); ok {
							if conn, _, err := hj.Hijack(); err == nil {
								conn.Close()
							}
						}
						return
					}
				}
				text, ok := files[name]
				if !ok {
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, text)
			}))
			defer srv.Close()

			folder := t.TempDir()
			sums, err := Release{Downloads: srv.URL, Attested: fine}.Get(t.Context(), "0.7.0", folder, true)
			if err == nil || sums != nil {
				t.Fatalf("%s: expected error, got sums=%v err=%v", mode, sums, err)
			}
			if mode == "checksum-mismatch" && !errors.Is(err, ErrRefused) {
				t.Fatalf("expected ErrRefused for checksum mismatch, got %v", err)
			}
			empty(t, folder)
		})
	}
}

// TestUnpackCorruptArchivesLeavesNoPartialBinary verifies corrupt/truncated
// .tar.gz and .zip archives return an error and never leave a partial gh binary.
func TestUnpackCorruptArchivesLeavesNoPartialBinary(t *testing.T) {
	dir := t.TempDir()

	// 1. Corrupt gzip header (.tar.gz)
	badGz := filepath.Join(dir, "bad.tar.gz")
	if err := os.WriteFile(badGz, []byte("not a gzip file"), 0o600); err != nil {
		t.Fatal(err)
	}
	out1 := filepath.Join(dir, "gh1")
	if err := unpack(badGz, "gh_test", out1); err == nil {
		t.Fatal("expected error on corrupt tar.gz")
	}
	if _, err := os.Stat(out1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial output left behind: %v", err)
	}

	// 2. Truncated tar.gz mid-entry (header declares 4096 bytes, stream truncated)
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	tw := tar.NewWriter(gw)
	_ = tw.WriteHeader(&tar.Header{Name: "gh_test/bin/gh", Mode: 0o755, Size: 4096, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("short-payload"))
	// Flush gzip without closing tar cleanly, then truncate the gzip bytes.
	_ = gw.Flush()
	truncGz := filepath.Join(dir, "trunc.tar.gz")
	raw := gzBuf.Bytes()
	if err := os.WriteFile(truncGz, raw[:max(1, len(raw)-5)], 0o600); err != nil {
		t.Fatal(err)
	}
	out2 := filepath.Join(dir, "gh2")
	if err := unpack(truncGz, "gh_test", out2); err == nil {
		t.Fatal("expected error on truncated tar.gz mid-entry")
	}
	if _, err := os.Stat(out2); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial gh left behind after truncated tar.gz: %v", err)
	}

	// 3. Corrupt zip archive
	badZip := filepath.Join(dir, "bad.zip")
	if err := os.WriteFile(badZip, []byte("PK\x03\x04corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	out3 := filepath.Join(dir, "gh3")
	if err := unpack(badZip, "gh_test", out3); err == nil {
		t.Fatal("expected error on corrupt zip")
	}
	if _, err := os.Stat(out3); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial gh left behind after corrupt zip: %v", err)
	}

	// 4. Valid zip missing expected bin/gh entry
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	f, _ := zw.Create("gh_test/README.md")
	f.Write([]byte("hello"))
	zw.Close()
	missingZip := filepath.Join(dir, "missing.zip")
	if err := os.WriteFile(missingZip, zipBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	out4 := filepath.Join(dir, "gh4")
	if err := unpack(missingZip, "gh_test", out4); err == nil {
		t.Fatal("expected error when bin/gh is missing from zip")
	}
	if _, err := os.Stat(out4); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected output created for missing entry: %v", err)
	}
}

// TestKeeperSwapPermissionFailurePreservesExistingBinary verifies that when
// swapping the binary fails due to permissions (e.g., read-only bin directory),
// the existing binary and settings remain completely intact and the record is
// rolled back so the old version continues running.
func TestKeeperSwapPermissionFailurePreservesExistingBinary(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires non-root Unix permissions")
	}
	k := has(t, "runs a moment")
	beforeSum, err := sumOf(k.Program)
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Dir(k.Program)
	// Make bin directory read-only so swap(fresh, k.Program) fails with EACCES,
	// while keeping the staged folder writable so copied() succeeds up to swap().
	if err := os.Chmod(binDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(binDir, 0o700) })

	// Keeper.Keep tries 0.7.0, fails during replace/swap, rolls back record,
	// and falls back to running existing 0.6.0 ("ends", exit code 0).
	if code := k.Keep(t.Context()); code != 0 {
		t.Fatalf("expected Keeper to fall back to existing 0.6.0 with exit 0, got %d", code)
	}
	afterSum, err := sumOf(k.Program)
	if err != nil || afterSum != beforeSum {
		t.Fatalf("existing binary changed after failed swap: before=%s after=%s err=%v", beforeSum, afterSum, err)
	}
	if data, err := os.ReadFile(k.Settings); err != nil || string(data) != "the settings" {
		t.Fatalf("settings altered after failed swap: %q, %v", string(data), err)
	}
	r := Read(k.File)
	if r.Try || r.Tried || r.Ready != nil || r.Failed == nil {
		t.Fatalf("unexpected update record after failed swap: %+v", r)
	}
	// Restore binDir permissions and confirm Clean removes leftover staging folder.
	if err := os.Chmod(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	Clean(k.Program, k.File)
	if left, _ := filepath.Glob(filepath.Join(binDir, prefix+"*")); len(left) != 0 {
		t.Fatalf("staging temp dirs left behind after Clean: %v", left)
	}
}
