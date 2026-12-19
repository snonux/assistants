package browser

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Status is one Manager's state: what a test of a single browser looks
// at. The daemon's answer to GET /v1/status is PoolStatus.
type Status struct {
	// Pages is how many of the chat contexts have a page open.
	Pages          int  `json:"pages"`
	Contexts       int  `json:"contexts"`     // live chat contexts
	MaxContexts    int  `json:"max_contexts"` // the cap
	BrowserRunning bool `json:"browser_running"`
	// ChromiumVersion is the running browser's own answer, or, before
	// the first start, the version of the package in the image.
	ChromiumVersion string `json:"chromium_version"`
	ChromiumProduct string `json:"chromium_product,omitempty"` // HeadlessChrome for headless_shell
	// MemoryBytes is the container's memory (cgroup memory.current, the
	// figure a limit acts on); 0 where there is no cgroup file.
	MemoryBytes int64 `json:"memory_bytes"`
	// BrowserRSSBytes sums the resident sets of Chromium's processes.
	// Shared pages are counted once per process, so it over-states.
	BrowserRSSBytes int64 `json:"browser_rss_bytes"`
}

// versionFile is written when the image is built: the Chromium package
// in it. The running browser's own answer wins once it has started.
const versionFile = "/usr/share/assistants/chromium-version"

// Status reports the state of this one browser.
func (m *Manager) Status() Status {
	m.mu.Lock()
	s := Status{Contexts: len(m.chats), MaxContexts: m.cfg.MaxContexts, BrowserRunning: m.proc != nil}
	for _, c := range m.chats {
		if c.tab != nil {
			s.Pages++
		}
	}
	s.ChromiumProduct, s.ChromiumVersion, _ = strings.Cut(m.version, "/")
	pid := 0
	if m.proc != nil {
		pid = m.proc.cmd.Process.Pid
	}
	m.mu.Unlock()
	if s.ChromiumVersion == "" {
		if b, err := os.ReadFile(versionFile); err == nil {
			s.ChromiumVersion = strings.TrimSpace(string(b))
		}
	}
	s.MemoryBytes = cgroupMemory()
	if pid != 0 {
		s.BrowserRSSBytes = groupRSS(pid)
	}
	return s
}

// cgroupFile reads a file of this process's cgroup (v2); "" where there
// is none.
func cgroupFile(name string) string {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if rest, ok := strings.CutPrefix(line, "0::"); ok {
			data, _ := os.ReadFile(filepath.Join("/sys/fs/cgroup", rest, name))
			return strings.TrimSpace(string(data))
		}
	}
	return ""
}

// cgroupMemory reads memory.current of the container.
func cgroupMemory() int64 {
	n, _ := strconv.ParseInt(cgroupFile("memory.current"), 10, 64)
	return n
}

// cgroupLimit reads memory.max; 0 when there is no limit ("max") or no
// cgroup file.
func cgroupLimit() int64 {
	n, _ := strconv.ParseInt(cgroupFile("memory.max"), 10, 64)
	return n
}

// workingMemory is the memory the container cannot give back, and its
// limit: memory.current without the inactive file cache, which the
// kernel drops before it kills anything (the figure the kubelet calls
// the working set). The scratch is a memory volume and counts in full.
func workingMemory() (used, limit int64) {
	used = cgroupMemory()
	for _, line := range strings.Split(cgroupFile("memory.stat"), "\n") {
		if v, ok := strings.CutPrefix(line, "inactive_file "); ok {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			used -= n
		}
	}
	return max(used, 0), cgroupLimit()
}

// groupRSS sums VmRSS over the processes of a process group.
func groupRSS(pgid int) int64 {
	ents, _ := os.ReadDir("/proc")
	var total int64
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		st, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// pid (comm) state ppid pgrp ...
		f := strings.Fields(string(st)[strings.LastIndex(string(st), ")")+1:])
		if len(f) < 3 || f[2] != strconv.Itoa(pgid) {
			continue
		}
		status, _ := os.ReadFile("/proc/" + e.Name() + "/status")
		for _, l := range strings.Split(string(status), "\n") {
			if v, ok := strings.CutPrefix(l, "VmRSS:"); ok {
				kb, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64)
				total += kb << 10
			}
		}
	}
	return total
}

// PoolStatus is what GET /v1/status tells the server: the limits, the
// memory, and every bot that has a browser or had one lately.
type PoolStatus struct {
	// Pages is how many chat contexts have a page open, over all browsers.
	Pages       int `json:"pages"`
	Browsers    int `json:"browsers"` // live Chromium processes
	MaxBrowsers int `json:"max_browsers"`
	Contexts    int `json:"contexts"` // live chat contexts over all browsers
	MaxContexts int `json:"max_contexts_per_browser"`
	MaxPages    int `json:"max_pages"`
	// ChromiumVersion is a running browser's own answer, or, before the
	// first start, the version of the package in the image.
	ChromiumVersion string `json:"chromium_version"`
	ChromiumProduct string `json:"chromium_product,omitempty"`
	// MemoryBytes is the container's memory.current, MemoryWorkingBytes
	// the part of it that cannot be given back (what the shedding goes
	// by), MemoryLimitBytes its memory.max; 0 where there is no cgroup
	// file or no limit.
	MemoryBytes        int64       `json:"memory_bytes"`
	MemoryWorkingBytes int64       `json:"memory_working_bytes"`
	MemoryLimitBytes   int64       `json:"memory_limit_bytes"`
	ShedPercent        int         `json:"memory_shed_percent"`
	Bots               []BotStatus `json:"bots"`
}

// BotStatus is one bot's browser.
type BotStatus struct {
	Bot      string `json:"bot"`
	Running  bool   `json:"running"`
	Contexts int    `json:"contexts"`
	// RSSBytes sums the resident sets of the browser's processes;
	// shared pages are counted once per process, so it over-states.
	RSSBytes    int64     `json:"rss_bytes"`
	LastUsed    time.Time `json:"last_used"`
	IdleSeconds int       `json:"idle_seconds"`
}

// Status reports the daemon's state.
func (p *Pool) Status() PoolStatus {
	s := PoolStatus{MaxBrowsers: p.cfg.MaxBrowsers, MaxContexts: p.cfg.MaxContexts, MaxPages: p.cfg.MaxPages,
		ShedPercent: p.cfg.ShedPercent, Bots: []BotStatus{}}
	p.mu.Lock()
	version := p.version
	all := make(map[string]*Manager, len(p.bots))
	for bot, m := range p.bots {
		all[bot] = m
	}
	p.mu.Unlock()
	for bot, m := range all {
		one := m.Status()
		last := m.load().last
		s.Bots = append(s.Bots, BotStatus{Bot: bot, Running: one.BrowserRunning, Contexts: one.Contexts,
			RSSBytes: one.BrowserRSSBytes, LastUsed: last.UTC(), IdleSeconds: int(time.Since(last).Seconds())})
		s.Contexts += one.Contexts
		s.Pages += one.Pages
		if one.BrowserRunning {
			s.Browsers++
			version = one.ChromiumProduct + "/" + one.ChromiumVersion
		}
	}
	sort.Slice(s.Bots, func(i, j int) bool { return s.Bots[i].Bot < s.Bots[j].Bot })
	s.ChromiumProduct, s.ChromiumVersion, _ = strings.Cut(version, "/")
	if s.ChromiumVersion == "" {
		if b, err := os.ReadFile(versionFile); err == nil {
			s.ChromiumProduct, s.ChromiumVersion = "", strings.TrimSpace(string(b))
		}
	}
	s.MemoryBytes = cgroupMemory()
	s.MemoryWorkingBytes, s.MemoryLimitBytes = workingMemory()
	return s
}
