package protocol

import "testing"

func TestProductOnlyRejectsPersonalWireData(t *testing.T) {
	for _, raw := range []string{
		`{"type":"connected","connection":"connection_a","name":"Desk","runner":"person_a","promptKept":false}`,
		`{"type":"products","products":[{"id":"product_a","name":"Shop","others":"everyone","people":1,"work":"open","users":[{"id":"person_a","name":"Sam"}]}]}`,
		`{"type":"answer","request":"request_a","allow":true,"by":"person_a"}`,
	} {
		if _, err := ReadFromServer([]byte(raw), ProductOnly); err == nil {
			t.Fatal("accepted personal wire data", raw)
		}
		if _, err := ReadFromServer([]byte(raw), Catalogs); err != nil {
			t.Fatal("broke the legacy contract", err)
		}
	}
	raw := `{"type":"connected","connection":"connection_a","name":"Desk","runner":"product_connection","promptKept":false}`
	if _, err := ReadFromServer([]byte(raw), ProductOnly); err != nil {
		t.Fatal(err)
	}
	h := Hello{Protocol: ProductOnly, Operator: "person_a"}
	if _, err := Write(h, ProductOnly); err == nil {
		t.Fatal("accepted an operator identity")
	}
}

func TestProductOnlySharedFixtures(t *testing.T) {
	reads(t, "product-only-from-server.json", ProductOnly, ReadFromServer, "connected", "products", "start", "answer")
	reads(t, "product-only-from-computer.json", ProductOnly, ReadFromComputer, "hello")
}
