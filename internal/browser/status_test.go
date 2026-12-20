package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestGroupResidentMemory(t *testing.T) {
	for _, tt := range []struct {
		name        string
		childRollup string
		wantKB      int64
	}{
		{name: "both PSS counters are readable", childRollup: "Pss: 40 kB\n", wantKB: 100},
		{name: "PSS is unavailable for one process", wantKB: 125},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeProcess := func(pid, group int, status, rollup string) {
				t.Helper()
				proc := filepath.Join(root, fmt.Sprint(pid))
				if err := os.Mkdir(proc, 0o700); err != nil {
					t.Fatal(err)
				}
				files := map[string]string{
					"stat":   fmt.Sprintf("%d (headless shell) S 1 %d\n", pid, group),
					"status": status,
				}
				if rollup != "" {
					files["smaps_rollup"] = rollup
				}
				for name, content := range files {
					if err := os.WriteFile(filepath.Join(proc, name), []byte(content), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			writeProcess(42, 42, "VmRSS: 105 kB\nRssAnon: 10 kB\nRssFile: 80 kB\nRssShmem: 15 kB\n", "Rss: 105 kB\nPss: 60 kB\n")
			writeProcess(43, 42, "VmRSS: 80 kB\nRssAnon: 20 kB\nRssFile: 50 kB\nRssShmem: 10 kB\n", tt.childRollup)
			writeProcess(44, 44, "VmRSS: 5000 kB\n", "Pss: 4000 kB\n")
			if got := groupRSSAt(root, 42); got != tt.wantKB*1024 {
				t.Errorf("group resident memory = %d bytes, want %d", got, tt.wantKB*1024)
			}
		})
	}
}
