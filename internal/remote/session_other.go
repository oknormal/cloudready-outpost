//go:build !linux

package remote

// ofSession is empty where Outpost starts with the variables of the person.
func ofSession() string { return "" }
