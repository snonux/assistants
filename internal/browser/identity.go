package browser

import (
	"os"
	"syscall"
)

// Keep the runtime account IDs in the range mapped by rootless Podman.
// The probe never visits a page and has an ID the pool never assigns.
const probeUID, firstBotUID, lastBotUID = 19999, 20000, 65533

func browserCredential(uid uint32) *syscall.Credential {
	if uid == 0 {
		return nil
	}
	return &syscall.Credential{Uid: uid, Gid: uid}
}

// browserDir leaves parent directories owned by the daemon. Chromium
// can traverse its own group's parents and write only the leaf paths
// designated for its profile and downloads.
func browserDir(path string, uid uint32, writable bool) error {
	mode := os.FileMode(0o700)
	if uid != 0 && !writable {
		mode = 0o710
	}
	if err := os.Mkdir(path, mode); err != nil {
		return err
	}
	if uid == 0 {
		return nil
	}
	owner := 0
	if writable {
		owner = int(uid)
	}
	if err := os.Chmod(path, mode); err != nil {
		return err
	}
	return os.Chown(path, owner, int(uid))
}
