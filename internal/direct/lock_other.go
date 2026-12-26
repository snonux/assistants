//go:build !unix

package direct

import "os"

// lockFile does nothing where there is no flock: two terminals in the same
// Direct mode chat at the same moment are then not kept apart.
func lockFile(*os.File) error { return nil }
