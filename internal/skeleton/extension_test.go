package skeleton

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// The assistants extension is TypeScript that pi loads in the agent
// container. Its logic without pi in it (file names, the wording of
// tool results, the bookkeeping of a deep research run) has tests of
// its own that node runs; this test starts them, so that `go test
// ./...` covers what the bots are given. Node strips the types itself
// from 22.18 on; without such a node the test is skipped.
func TestExtensionLibrary(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	file := filepath.Join("..", "..", "agent", "pi", "extensions", "assistants-lib.test.ts")
	if err := exec.Command(node, "--input-type=module-typescript", "-e", "const x: number = 1").Run(); err != nil {
		t.Skip("this node does not run TypeScript")
	}
	out, err := exec.Command(node, "--test", file).CombinedOutput()
	if err != nil {
		t.Fatalf("node --test %s: %v\n%s", file, err, out)
	}
}
