package settings

import (
	"path/filepath"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestProductOnlyMigrationKeepsPersonalRulesClosed(t *testing.T) {
	s := store(t)
	folder := filepath.Join(t.TempDir(), "products", "shop")
	if _, err := s.Change(func(now *Settings) error {
		now.Products = []Product{{ID: "shop", Name: "Shop", Folder: folder, Others: protocol.Yes}}
		now.People = []Own{{ID: "person_restricted", Name: "Restricted", Commands: protocol.Never}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	credential := protocol.NewCredential()
	if err := s.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	offer := protocol.MigrationProduct{ID: "shop", Name: "Shop", Computer: "computer_shop"}
	if _, _, err := s.StageProductMigration(Server, credential, folder, offer); err == nil {
		t.Fatal("discarded personal rules during migration")
	}
	if all, err := s.ProductMigrations(); err != nil || len(all) != 0 {
		t.Fatal("failed migration staged credentials", all, err)
	}
	if _, err := s.Change(func(now *Settings) error { now.People = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	candidate, _, err := s.StageProductMigration(Server, credential, folder, offer)
	if err != nil || !candidate.ProductOnly || !candidate.Approved {
		t.Fatal(candidate, err)
	}
	if _, err := s.Change(func(now *Settings) error {
		now.People = []Own{{ID: "person_restricted", Name: "Restricted", Commands: protocol.Never}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshProductMigration(candidate); err == nil {
		t.Fatal("a concurrent personal rule was lost")
	}
	if _, err := s.PromoteProductMigration(candidate); err == nil {
		t.Fatal("promoted a candidate despite new personal rules")
	}
	if key, _ := s.Credential(); key != credential {
		t.Fatal("failed upgrade changed the legacy key")
	}
}
