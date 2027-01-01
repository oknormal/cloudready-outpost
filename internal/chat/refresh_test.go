package chat

import (
	"bufio"
	"strings"
	"testing"
)

func TestToolsChangedNotification(t *testing.T) {
	tools, _ := delegatedTools(t)
	ctx := t.Context()
	if _, err := tools.list(ctx, nil); err != nil {
		t.Fatal(err)
	}
	stream := "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\ndata: {\"id\":42,\"result\":{}}\n\n"
	_, err := tools.Chat.events(ctx, bufio.NewReader(strings.NewReader(stream)), "", "", func(l line) bool { return string(l.ID) == "42" })
	if err != nil || tools.Chat.changes.Load() != 1 {
		t.Fatal(err)
	}
	if tools.Changed(ctx) || tools.checked != 1 {
		t.Fatal("unchanged tools should not restart a session")
	}
	tools.pages["{}"] = [32]byte{}
	tools.Chat.changes.Add(1)
	if !tools.Changed(ctx) {
		t.Fatal("cached list did not refresh")
	}
}
