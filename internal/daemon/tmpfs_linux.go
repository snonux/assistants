package daemon

import "syscall"

// tmpfsMagic is the file system type of tmpfs (linux/magic.h).
const tmpfsMagic = 0x01021994

// memoryOnly reports whether dir is on a tmpfs: a memory-medium
// emptyDir in Kubernetes, a tmpfs volume in podman.
func memoryOnly(dir string) bool {
	var st syscall.Statfs_t
	return syscall.Statfs(dir, &st) == nil && st.Type == tmpfsMagic
}
