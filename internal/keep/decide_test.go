package keep

import "testing"

func TestProtectedUnderOtherNames(t *testing.T) {
	more := []string{".codex/config.toml", ".codex/hooks.json", ".tool/class"}
	for _, p := range []string{"/x/.mcp.json", "/x/.MCP.JSON", "/x/.mcp.jſon", "/x/.claude/ſettings.json", "/x/.codex/hoo\u212as.json", "/x/.codex/conﬁg.toml", "/x/.CODEX/CONﬁG.toml", "/x/.tool/claß", "/x/.tool/CLAẞ/a"} {
		if !Protected(p, more...) {
			t.Error("not protected:", p)
		}
	}
	for _, p := range []string{"/x/mcp.json", "/x/ﬁle", "/x/.codex/conﬂg.toml", "/x/.tool/claſ"} {
		if Protected(p, more...) {
			t.Error("protected:", p)
		}
	}
}
