package browser

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"git.buetow.org/assistants/internal/browser/cdp"
)

// proc is one running Chromium, spoken to over its debugging pipe: the
// browser reads commands on its fd 3 and writes answers on its fd 4. No
// DevTools port is opened, so nothing else in the pod can drive it.
type proc struct {
	conn      *cdp.Conn
	cmd       *exec.Cmd
	product   string // e.g. HeadlessChrome/159.0.8154.107
	userAgent string // what the browser says of itself
	profile   string // its user data directory, deleted when it stops
	waited    chan struct{}
}

// flags are what the spikes found necessary, each with its reason.
func flags(cfg Config, profile, proxy, ua string) []string {
	args := []string{
		"--headless", "--remote-debugging-pipe", "--user-data-dir=" + profile,
		// A cross-site iframe gets its own process, as in a desktop
		// browser; headless_shell does not do that by default.
		"--site-per-process",
		"--no-first-run", "--no-default-browser-check", "--disable-gpu", "--mute-audio",
		// Nothing the browser does on its own account: no update checks,
		// no sync, no crash uploads, no extensions.
		"--disable-background-networking", "--disable-component-update", "--disable-sync",
		"--disable-extensions", "--disable-default-apps", "--disable-breakpad", "--disable-crash-reporter",
		"--hide-scrollbars", "--window-size=1280,900",
		// Everything goes through the daemon's proxy (proxy.go), also
		// loopback addresses, which Chromium would otherwise connect to
		// directly. WebRTC may not open UDP sockets past the proxy.
		"--proxy-server=http://" + proxy, "--proxy-bypass-list=<-loopback>",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--lang=" + cfg.Locale, "--accept-lang=" + acceptLang(cfg.Locale),
	}
	if ua != "" {
		args = append(args, "--user-agent="+ua)
	}
	if cfg.NoSandbox {
		args = append(args, "--no-sandbox")
	}
	return args
}

// acceptLang is the Accept-Language list of a locale: de-DE,de,en.
func acceptLang(locale string) string {
	parts := []string{locale}
	if i := strings.IndexByte(locale, '-'); i > 0 {
		parts = append(parts, locale[:i])
	}
	if !strings.HasPrefix(locale, "en") {
		parts = append(parts, "en")
	}
	return strings.Join(parts, ",")
}

// start makes the two pipes the browser talks through (it reads commands
// on fd 3 and writes events on fd 4) and starts it in a fresh profile.
// It gives the ends the daemon keeps: the browser's output and the
// daemon's input. A start that fails leaves nothing behind: without
// this every failed start kept two pipes and a profile directory, and a
// daemon that keeps failing to start browsers ran out of descriptors.
func start(cfg Config, profile, proxy, ua string) (cmd *exec.Cmd, weRead, weWrite *os.File, err error) {
	var browserWrites *os.File // the browser's end of its output
	browserReads, weWrite, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	discard := func(cause error) error {
		for _, f := range []*os.File{browserReads, weWrite, weRead, browserWrites} {
			f.Close()
		}
		_ = os.RemoveAll(profile)
		return cause
	}
	weRead, browserWrites, err = os.Pipe()
	if err != nil {
		return nil, nil, nil, discard(err)
	}
	cmd = exec.Command(cfg.Bin, flags(cfg, profile, proxy, ua)...)
	// The browser reads commands on fd 3 and writes events on fd 4.
	cmd.ExtraFiles = []*os.File{browserReads, browserWrites}
	// Chromium's stderr is chatty and can name page addresses; it is
	// not passed into the daemon's log.
	cmd.Stderr = nil
	// Pass only Chromium's home and temp paths. Keep the system temp
	// path in unprivileged development, where full Chromium builds a
	// Unix socket whose name must fit the kernel's path limit.
	tmp := os.TempDir()
	if cfg.uid != 0 {
		tmp = profile
	}
	cmd.Env = []string{"HOME=" + profile, "TMPDIR=" + tmp}
	if cfg.Timezone != "" {
		// The process's zone is every page's and every worker's zone.
		cmd.Env = append(cmd.Env, "TZ="+cfg.Timezone)
	}
	// Its own process group: stop can signal the whole tree.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: browserCredential(cfg.uid)}
	if err = cmd.Start(); err != nil {
		return nil, nil, nil, discard(fmt.Errorf("cannot start the browser: %w", err))
	}
	// The browser holds its own copies of these two now.
	browserReads.Close()
	browserWrites.Close()
	return cmd, weRead, weWrite, nil
}

// launch starts Chromium with a fresh profile and waits for its first
// answer.
func launch(cfg Config, proxy, ua string, onEvent func(cdp.Event)) (*proc, error) {
	// A profile is never reused: it may hold what a page left behind.
	// Each launch gets its own directory, because the browser before
	// may still be going down in its old one.
	profile := filepath.Join(cfg.Scratch, "profile-"+randomHex(6))
	if err := browserDir(profile, cfg.uid, true); err != nil {
		_ = os.Remove(profile)
		return nil, err
	}
	cmd, weRead, weWrite, err := start(cfg, profile, proxy, ua)
	if err != nil {
		return nil, err
	}
	p := &proc{cmd: cmd, profile: profile, waited: make(chan struct{})}
	go func() { cmd.Wait(); close(p.waited) }()
	p.conn = cdp.NewConn(weRead, weWrite, onEvent)
	var v struct{ Product, UserAgent string }
	if err := p.conn.CallTimeout(20*time.Second, "", "Browser.getVersion", nil, &v); err != nil {
		p.stop()
		return nil, fmt.Errorf("the browser did not answer: %w", err)
	}
	p.product, p.userAgent = v.Product, v.UserAgent
	return p, nil
}

// stop asks the browser to quit, then makes sure: closes the pipe,
// waits, and kills the process group if it lingers.
//
// Renderers and helpers that outlive the main process are re-parented
// to PID 1. The image runs the daemon under tini, which reaps them; the
// daemon itself does not (run as PID 1 it would leave zombies).
func (p *proc) stop() {
	p.conn.CallTimeout(3*time.Second, "", "Browser.close", nil, nil)
	p.conn.Close()
	select {
	case <-p.waited:
	case <-time.After(5 * time.Second):
		syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		<-p.waited
	}
	// Whatever is left of the group (should be nothing).
	syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	os.RemoveAll(p.profile)
}

var headlessRe = regexp.MustCompile(`HeadlessChrome/(\d+)[\d.]*`)

// honestUA is the browser's own user agent as a desktop Chromium of
// the same version writes it: without the word that makes sites refuse
// it, and with the version shortened to its major number (desktop
// Chromium has sent "159.0.0.0" since user-agent reduction; only
// headless_shell still sends all four parts). It claims nothing the
// browser is not: the same engine, major version and platform.
func honestUA(own string) string {
	return headlessRe.ReplaceAllString(own, "Chrome/$1.0.0.0")
}

// uaMetadata is what the browser answers to client hints (Sec-CH-UA
// headers, navigator.userAgentData), where headless_shell would name
// itself "HeadlessChrome" again. The brand is Chromium with the real
// version, beside the placeholder brand every Chromium sends.
func uaMetadata(product string) cdp.M {
	_, full, _ := strings.Cut(product, "/")
	major, _, _ := strings.Cut(full, ".")
	arch := map[string]string{"amd64": "x86", "arm64": "arm"}[runtime.GOARCH]
	return cdp.M{
		"brands":          []cdp.M{{"brand": "Chromium", "version": major}, {"brand": "Not/A)Brand", "version": "8"}},
		"fullVersionList": []cdp.M{{"brand": "Chromium", "version": full}, {"brand": "Not/A)Brand", "version": "8.0.0.0"}},
		"platform":        "Linux", "platformVersion": "", "architecture": arch, "model": "", "mobile": false, "bitness": "64",
	}
}
