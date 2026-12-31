package settings

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// ProductConnection is kept apart from the legacy account login. The credential never goes into the settings or the window state.
type ProductConnection struct {
	// ProductOnly fences new bindings from identity-bearing protocol downgrade. Missing means a legacy binding.
	ProductOnly bool             `json:"productOnly,omitempty"`
	Server      string           `json:"server"`
	Product     protocol.Product `json:"product"`
	Computer    string           `json:"computer"`
	Credential  string           `json:"credential"`
}

// PairingCandidate is the device's side of an approved claim. Only the digest of the code is kept.
type PairingCandidate struct {
	ProductConnection
	Folder         string `json:"folder"`
	CodeDigest     string `json:"codeDigest"`
	PreviousDigest string `json:"previousDigest,omitempty"`
}

// ProductBinding holds local consent for a specific connection. With no credential it records a disconnected product.
type ProductBinding struct {
	ProductConnection
	Approved      bool   `json:"approved,omitempty"`
	Operator      string `json:"operator,omitempty"`
	Disconnecting bool   `json:"disconnecting,omitempty"`
}

type productCredentials struct {
	Installation string                        `json:"installation"`
	Products     map[string]ProductBinding     `json:"products,omitempty"`
	Candidates   map[string]PairingCandidate   `json:"candidates,omitempty"`
	Migrations   map[string]MigrationCandidate `json:"migrations,omitempty"`
	// Old one-product format, read when upgrading existing data.
	Pending  *PairingCandidate  `json:"pending,omitempty"`
	Active   *ProductConnection `json:"active,omitempty"`
	Approved bool               `json:"approved,omitempty"`
}

func (s Store) productCredentialFile() string { return s.path("product-credentials") }
func (s Store) productCredentialLock() string { return s.path("product-credentials.lock") }

// LockProductConnections serializes attachment and legacy login across processes.
func (s Store) LockProductConnections() (func(), error) {
	if err := private.Folder(s.Folder); err != nil {
		return nil, err
	}
	return private.Lock(s.productCredentialLock())
}

func (s Store) productCredentials() (productCredentials, error) {
	found := productCredentials{Products: map[string]ProductBinding{}, Candidates: map[string]PairingCandidate{}, Migrations: map[string]MigrationCandidate{}}
	data, err := private.Read(s.productCredentialFile(), largest)
	if errors.Is(err, fs.ErrNotExist) {
		return found, nil
	}
	if err != nil {
		return found, err
	}
	data, err = private.Unseal(data)
	if err != nil {
		return found, errors.New("the product credentials can’t be opened")
	}
	if err := json.Unmarshal(data, &found, json.RejectUnknownMembers(true)); err != nil {
		return productCredentials{}, errors.New("the product credentials can’t be read")
	}
	if found.Products == nil {
		found.Products = map[string]ProductBinding{}
	}
	if found.Migrations == nil {
		found.Migrations = map[string]MigrationCandidate{}
	}
	if found.Candidates == nil {
		found.Candidates = map[string]PairingCandidate{}
	}
	if pending := found.Pending; pending != nil {
		if _, exists := found.Candidates[pending.Product.ID]; !exists {
			found.Candidates[pending.Product.ID] = *pending
		}
		found.Pending = nil
	}
	if found.Active != nil {
		if _, exists := found.Products[found.Active.Product.ID]; !exists {
			found.Products[found.Active.Product.ID] = ProductBinding{ProductConnection: *found.Active, Approved: found.Approved}
		}
		found.Active, found.Approved = nil, false
	}
	return found, nil
}

func (s Store) writeProductCredentials(found productCredentials) error {
	data, err := json.Marshal(found)
	if err != nil {
		return errors.New("the product credentials can’t be encoded")
	}
	sealed, err := private.Seal(data)
	if err != nil {
		return err
	}
	return private.Write(s.productCredentialFile(), sealed)
}

func (s Store) ProductBindings() ([]ProductBinding, error) {
	found, err := s.productCredentials()
	ids := slices.Sorted(maps.Keys(found.Products))
	all := make([]ProductBinding, 0, len(ids))
	for _, id := range ids {
		all = append(all, found.Products[id])
	}
	return all, err
}

// ProductConnection returns any connected product for commands that report whether Outpost is set up.
func (s Store) ProductConnection() (*ProductConnection, error) {
	all, err := s.ProductBindings()
	for _, binding := range all {
		if binding.Credential != "" {
			return &binding.ProductConnection, err
		}
	}
	return nil, err
}

func pairingDigest(code string) string {
	digest := sha256.Sum256([]byte(code))
	return hex.EncodeToString(digest[:])
}

// PendingConnection finds the reviewed product after a lost claim response or computer restart.
func (s Store) PendingConnection(server, code string) (*PairingCandidate, error) {
	found, err := s.productCredentials()
	digest := pairingDigest(code)
	for _, pending := range found.Candidates {
		if pending.Server == server && pending.CodeDigest == digest {
			return &pending, err
		}
	}
	return nil, err
}

// StageProductConnection saves the candidate before the remote claim. Callers hold LockProductConnections.
func (s Store) StageProductConnection(server, code string, product protocol.Product, folder string, rotate *ProductConnection) (PairingCandidate, string, error) {
	found, err := s.productCredentials()
	if err != nil {
		return PairingCandidate{}, "", err
	}
	existing := found.Products[product.ID]
	computer, previous := "", ""
	if rotate != nil {
		if existing.ProductConnection != *rotate || rotate.Credential == "" || existing.Disconnecting {
			return PairingCandidate{}, "", errors.New("this product connection changed")
		}
		computer, previous = rotate.Computer, pairingDigest(rotate.Credential)
	} else if existing.Credential != "" {
		return PairingCandidate{}, "", errors.New("this product is connected already")
	}
	if found.Installation == "" {
		found.Installation = "install_" + strings.ToLower(rand.Text())
	}
	digest := pairingDigest(code)
	p := found.Candidates[product.ID]
	if p.Server != server || p.CodeDigest != digest || p.PreviousDigest != previous || p.Computer != computer {
		p = PairingCandidate{
			ProductConnection: ProductConnection{ProductOnly: rotate == nil || rotate.ProductOnly, Server: server, Product: product, Computer: computer, Credential: protocol.NewProductCredential()},
			CodeDigest:        digest, PreviousDigest: previous,
		}
	}
	p.Folder = folder
	found.Candidates[product.ID] = p
	return p, found.Installation, s.writeProductCredentials(found)
}

// PromoteProductConnection opens a successful claim for streaming. Callers hold LockProductConnections.
// Recovery can promote a replacement when CloudReady accepts its key before the claim reply arrives.
func (s Store) PromoteProductConnection(candidate PairingCandidate, paired protocol.PairedAs) (ProductBinding, error) {
	found, err := s.productCredentials()
	if err != nil {
		return ProductBinding{}, err
	}
	if paired.Product.ID != candidate.Product.ID || candidate.Computer != "" && paired.Computer != candidate.Computer {
		return ProductBinding{}, errors.New("the pairing reply isn’t for the connection you reviewed")
	}
	active := found.Products[candidate.Product.ID]
	if active.Server == candidate.Server && active.Credential == candidate.Credential && active.Computer == paired.Computer {
		return active, nil
	}
	if found.Candidates[candidate.Product.ID] != candidate {
		return ProductBinding{}, errors.New("another pairing attempt replaced the claim on this computer")
	}
	if candidate.PreviousDigest == "" {
		if active.Credential != "" {
			return ProductBinding{}, errors.New("this product is connected already")
		}
		active = ProductBinding{}
	} else if active.Server != candidate.Server || active.Computer != candidate.Computer ||
		active.Credential == "" || pairingDigest(active.Credential) != candidate.PreviousDigest {
		return ProductBinding{}, errors.New("the active key changed while the replacement was being confirmed")
	}
	active.ProductConnection = candidate.ProductConnection
	active.Product, active.Computer = paired.Product, paired.Computer
	found.Products[active.Product.ID] = active
	delete(found.Candidates, active.Product.ID)
	return active, s.writeProductCredentials(found)
}

// RejectProductKey handles an unauthorized stream or an acknowledged disconnect. It never retires a successor.
func (s Store) RejectProductKey(before ProductConnection, recoverRotation bool) (candidate *PairingCandidate, retired bool, err error) {
	unlock, err := s.LockProductConnections()
	if err != nil {
		return nil, false, err
	}
	defer unlock()
	found, err := s.productCredentials()
	if err != nil {
		return nil, false, err
	}
	binding := found.Products[before.Product.ID]
	if binding.ProductConnection != before {
		return nil, false, nil
	}
	pending := found.Candidates[before.Product.ID]
	if recoverRotation && pending.Server == before.Server && pending.Computer == before.Computer &&
		pending.PreviousDigest != "" && pending.PreviousDigest == pairingDigest(before.Credential) {
		return &pending, false, nil
	}
	binding.Credential, binding.Approved, binding.Operator, binding.Disconnecting = "", false, "", false
	found.Products[before.Product.ID] = binding
	delete(found.Candidates, before.Product.ID)
	return nil, true, s.writeProductCredentials(found)
}

// ProductAccess says whether the current binding still has local approval.
func (s Store) ProductAccess(connection ProductConnection) bool {
	found, err := s.productCredentials()
	binding := found.Products[connection.Product.ID]
	return err == nil && binding.ProductConnection == connection && binding.Approved
}

// ChangeProductBinding records a local permission or lifecycle decision for the current binding.
func (s Store) ChangeProductBinding(connection ProductConnection, change func(*ProductBinding)) error {
	unlock, err := s.LockProductConnections()
	if err != nil {
		return err
	}
	defer unlock()
	found, err := s.productCredentials()
	if err != nil {
		return err
	}
	binding := found.Products[connection.Product.ID]
	if binding.ProductConnection != connection || binding.Credential == "" {
		return errors.New("this product connection changed")
	}
	change(&binding)
	found.Products[connection.Product.ID] = binding
	return s.writeProductCredentials(found)
}

func (s Store) ProductStarts(connection ProductConnection) string {
	return s.path("starts-" + pairingDigest(connection.Server+"\n"+connection.Product.ID+"\n"+connection.Computer) + ".json")
}
