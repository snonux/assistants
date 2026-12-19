//go:build !linux

package daemon

// memoryOnly cannot tell on this system; the server runs in a Linux
// container, and elsewhere it has no temporary chats.
func memoryOnly(string) bool { return false }
