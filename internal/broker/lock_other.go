//go:build !unix

package broker

// lockDataDir is a no-op where flock is unavailable. Two brokers on one data
// dir are then the operator's problem; see lock_unix.go for what it prevents.
func lockDataDir(string) (func(), error) { return func() {}, nil }
