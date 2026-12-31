package settings

import (
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// MigrationCandidate keeps the same claimant and local sharing decision across retries.
type MigrationCandidate struct {
	ProductConnection
	LegacyDigest string `json:"legacyDigest"`
	Folder       string `json:"folder"`
	Approved     bool   `json:"approved,omitempty"`
}

func (m MigrationCandidate) MatchesLegacy(credential string) bool {
	return credential != "" && m.LegacyDigest == pairingDigest(credential)
}

func (s Store) ProductMigrations() ([]MigrationCandidate, error) {
	found, err := s.productCredentials()
	all := make([]MigrationCandidate, 0, len(found.Migrations))
	for _, id := range slices.Sorted(maps.Keys(found.Migrations)) {
		all = append(all, found.Migrations[id])
	}
	return all, err
}

// StageProductMigration stores the candidate before attempting the remote stage request.
func (s Store) StageProductMigration(server, legacy, folder string, offered protocol.MigrationProduct) (MigrationCandidate, string, error) {
	unlock, err := s.LockProductConnections()
	if err != nil {
		return MigrationCandidate{}, "", err
	}
	defer unlock()
	credential, err := s.Credential()
	if err != nil || credential == "" || credential != legacy {
		return MigrationCandidate{}, "", errors.New("the account connection changed")
	}
	found, err := s.productCredentials()
	if err != nil {
		return MigrationCandidate{}, "", err
	}
	if found.Products[offered.ID].Credential != "" {
		return MigrationCandidate{}, "", errors.New("this product already has a scoped connection")
	}
	if found.Installation == "" {
		found.Installation = "install_" + strings.ToLower(rand.Text())
	}
	candidate := found.Migrations[offered.ID]
	if candidate.Server != server || candidate.Computer != offered.Computer || !candidate.MatchesLegacy(legacy) {
		candidate = MigrationCandidate{
			ProductConnection: ProductConnection{ProductOnly: true, Server: server, Product: protocol.Product{ID: offered.ID, Name: offered.Name},
				Computer: offered.Computer, Credential: protocol.NewProductCredential()},
			LegacyDigest: pairingDigest(legacy),
		}
	}
	approved, _, release, err := s.migrationApproval(offered.ID, folder)
	if err != nil {
		return MigrationCandidate{}, "", err
	}
	defer release()
	candidate.Folder, candidate.Approved = folder, approved
	found.Migrations[offered.ID] = candidate
	return candidate, found.Installation, s.writeProductCredentials(found)
}

// RefreshProductMigration carries current local consent into the candidate's hello, even after a restart.
func (s Store) RefreshProductMigration(candidate MigrationCandidate) (MigrationCandidate, error) {
	unlock, err := s.LockProductConnections()
	if err != nil {
		return MigrationCandidate{}, err
	}
	defer unlock()
	found, err := s.productCredentials()
	if err != nil {
		return MigrationCandidate{}, err
	}
	if found.Migrations[candidate.Product.ID] != candidate {
		return MigrationCandidate{}, errors.New("the local upgrade was replaced")
	}
	approved, _, release, err := s.migrationApproval(candidate.Product.ID, candidate.Folder)
	if err != nil {
		return MigrationCandidate{}, err
	}
	defer release()
	if candidate.Approved == approved {
		return candidate, nil
	}
	candidate.Approved = approved
	found.Migrations[candidate.Product.ID] = candidate
	return candidate, s.writeProductCredentials(found)
}

// migrationApproval keeps the settings lock until the caller has recorded its decision in protected storage.
// Callers already hold the connection lock, in the same order as SaveAccount.
func (s Store) migrationApproval(product, folder string) (approved, disconnecting bool, release func(), err error) {
	unlock, err := private.Lock(s.lock())
	if err != nil {
		return false, false, nil, err
	}
	now, _, err := s.load()
	if err != nil {
		unlock()
		return false, false, nil, err
	}
	if len(now.People) != 0 {
		unlock()
		return false, false, nil, errors.New("legacy personal rules cannot be transferred automatically; review them in CloudReady before upgrading")
	}
	if slices.Contains(now.Leaving, product) {
		return false, true, unlock, nil
	}
	p := now.Product(product)
	if p == nil || folder == "" || p.Folder != folder {
		unlock()
		return false, false, nil, errors.New("the product folder changed before the upgrade")
	}
	return p.Others == protocol.Yes, false, unlock, nil
}

// PromoteProductMigration runs only after the candidate has opened its authenticated scoped connection.
func (s Store) PromoteProductMigration(candidate MigrationCandidate) (ProductBinding, error) {
	unlock, err := s.LockProductConnections()
	if err != nil {
		return ProductBinding{}, err
	}
	defer unlock()
	found, err := s.productCredentials()
	if err != nil {
		return ProductBinding{}, err
	}
	active := found.Products[candidate.Product.ID]
	if active.ProductConnection == candidate.ProductConnection {
		return active, nil
	}
	if active.Credential != "" || found.Migrations[candidate.Product.ID] != candidate {
		return ProductBinding{}, errors.New("the local upgrade was replaced")
	}
	approved, disconnecting, release, err := s.migrationApproval(candidate.Product.ID, candidate.Folder)
	if err != nil {
		return ProductBinding{}, err
	}
	defer release()
	active = ProductBinding{ProductConnection: candidate.ProductConnection, Approved: approved, Disconnecting: disconnecting}
	found.Products[candidate.Product.ID] = active
	delete(found.Migrations, candidate.Product.ID)
	return active, s.writeProductCredentials(found)
}
