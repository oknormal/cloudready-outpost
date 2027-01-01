package claude

import (
	"context"
	"encoding/json/jsontext"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"os"
	"strings"
	"testing"
)

func TestProbeReadsModelsWithoutPrompt(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	s := &session{in: writer}
	var inventory protocol.Inventory
	s.inventory = &inventory
	lines := make(chan message, 1)
	lines <- message{Type: "control_response", Response: response{RequestID: "outpost-discovery", Subtype: "success", Response: jsontext.Value(`{"models":[{"value":"provider/model-1","resolvedModel":"provider/model-1","displayName":"Model","supportedEffortLevels":["high","max"]}],"account":{"token":"must not cross"}}`)}}
	if err := s.probe(context.Background(), lines, make(chan error, 1)); err != nil {
		t.Fatal(err)
	}
	if len(inventory.Models) != 1 || inventory.Models[0].ID != "provider/model-1" || len(inventory.Models[0].Efforts) != 2 || !inventory.ManualModel || !inventory.ManualEffort {
		t.Fatalf("bad inventory: %+v", inventory)
	}
	buf := make([]byte, 2048)
	n, err := reader.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(buf[:n]), `"subtype":"initialize"`) || strings.Contains(string(buf[:n]), `"type":"user"`) {
		t.Fatalf("unexpected input: %s", buf[:n])
	}
}
