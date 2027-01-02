package keep

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestImagesWhileAnAgentStays(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", "")
	d, store := dockers{}, settings.Store{Folder: t.TempDir()}
	put := func(product string) {
		t.Helper()
		p := filepath.Join(store.Docker(), "images", product)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-60 * 24 * time.Hour)
		os.Chtimes(p, old, old)
	}
	there := func(when, product string, want bool) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(store.Docker(), "images", product)); (err == nil) != want {
			t.Error(when, product, err)
		}
	}
	end := d.use(store, "stays")
	put("stays")
	put("left")
	d.use(store, "other")()
	there("on the same day", "left", true)
	d.cleaned = d.cleaned.Add(-25 * time.Hour)
	d.use(store, "other")()
	there("a day later", "left", false)
	there("a day later", "stays", true)
	end()
	d.use(store, "other")()
	there("without an agent", "stays", false)
}
