package commands

import "slices"

var (
	// outpostShows are commands of Outpost that change nothing in it. "deploy-ref" has a question of its own.
	outpostShows = []string{"help", "-h", "--help", "status", "version", "prompt", "open", "deploy-ref"}
	// outpostLists are those that only show something while nothing comes after them.
	outpostLists = []string{"agents", "permissions", "limit", "websites", "logins", "folder", "folders", "products", "migrate"}
)

// showsOutpost says that Outpost changes nothing with these arguments. What isn't known here counts as a change.
func showsOutpost(args []string) bool {
	return len(args) == 0 || slices.Contains(outpostShows, args[0]) || len(args) == 1 && slices.Contains(outpostLists, args[0]) ||
		len(args) == 2 && has(args[1:], "-h", "-help", "--help")
}
