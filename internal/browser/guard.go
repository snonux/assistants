package browser

import (
	"encoding/json"
	"sort"
	"strings"
)

// pageGuard is the script installed in every page and frame before its
// own scripts run. The network hold cannot see a WebSocket message, a
// WebRTC data channel or a request a worker makes after it started.
// So, where the address rules allow only the configured hosts, those
// channels are kept for exactly those hosts and refused everywhere
// else; the allow list is a development exception, as in the proxy.
//
// In a normal pod the allow list is empty, so all of them are refused:
// a bot may still read a page, but a page cannot send what was typed
// through a channel the confirmation cannot see.
func pageGuard(allow map[string]bool) string {
	hosts := make([]string, 0, len(allow))
	for h, ok := range allow {
		if ok {
			hosts = append(hosts, strings.ToLower(h))
		}
	}
	sort.Strings(hosts)
	list, _ := json.Marshal(hosts)
	return strings.Replace(pageGuardJS, "__ALLOWED_HOSTS__", string(list), 1)
}

const pageGuardJS = `(function(){
  // The daemon reports and closes extra windows. Chromium can return
  // a blank window before the daemon sees its target, so ask Chromium
  // itself to keep the new window disconnected from the opener.
  const open = window.open.bind(window);
  window.open = function(url, target) {
    return open(url, target, 'noopener');
  };
  const allowed = new Set(__ALLOWED_HOSTS__);
  function hostOf(u) {
    try {
      if (u.protocol === 'blob:') return new URL(u.pathname).host.toLowerCase();
      return u.host.toLowerCase();
    } catch (e) { return ''; }
  }
  function ok(raw, schemes) {
    try {
      const u = new URL(String(raw), location.href);
      if (!schemes.has(u.protocol)) return false;
      return allowed.has(hostOf(u));
    } catch (e) { return false; }
  }
  function refused(what) {
    try { console.warn('assistants: ' + what + ' was refused by the submit policy'); } catch (e) {}
  }
  function statics(G, Real) {
    for (const k of Object.getOwnPropertyNames(Real)) {
      if (!(k in G)) { try { G[k] = Real[k]; } catch (e) {} }
    }
    return G;
  }
  // A wrapped constructor gets a prototype whose constructor is the
  // wrapper, not the native one: a page must not be able to take the
  // native constructor back out of .prototype.constructor.
  function ctor(Real, decide, fake, name) {
    function G(a, b) {
      if (decide(a)) { refused(name); return fake(); }
      return b === undefined ? new Real(a) : new Real(a, b);
    }
    // The native prototype must not be reachable: its constructor
    // would be the native one. Sharing the object and replacing the
    // constructor keeps instanceof and the native methods, without a
    // parent object that still names the native constructor.
    G.prototype = Real.prototype;
    G.prototype.constructor = G;
    return statics(G, Real);
  }
  const http = new Set(['http:', 'https:']);
  const sockets = new Set(['http:', 'https:', 'ws:', 'wss:']);
  const blobs = new Set(['blob:']);
  function fakeSocket() {
    const fake = new EventTarget();
    fake.readyState = 3;
    fake.send = function() {};
    fake.close = function() {};
    setTimeout(function() { const ev = new Event('error'); if (fake.onerror) fake.onerror(ev); fake.dispatchEvent(ev); }, 0);
    return fake;
  }
  if (window.WebSocket) {
    window.WebSocket = ctor(window.WebSocket, u => !ok(u, sockets), fakeSocket, 'WebSocket');
  }
  function fakeWorker() {
    const fake = new EventTarget();
    fake.postMessage = function() {};
    fake.terminate = function() {};
    setTimeout(function() { const ev = new Event('error'); if (fake.onerror) fake.onerror(ev); fake.dispatchEvent(ev); }, 0);
    return fake;
  }
  function guardWorker(name) {
    const Real = window[name];
    if (!Real) return;
    window[name] = ctor(Real, u => !(ok(u, http) || ok(u, blobs)), fakeWorker, name);
  }
  guardWorker('Worker');
  guardWorker('SharedWorker');
  if (window.ServiceWorkerContainer) {
    const reg = window.ServiceWorkerContainer.prototype.register;
    window.ServiceWorkerContainer.prototype.register = function(url, options) {
      if (!ok(url, http)) { refused('service worker'); return Promise.reject(new DOMException('blocked', 'SecurityError')); }
      return reg.call(this, url, options);
    };
  }
  if (window.Worklet) {
    const add = window.Worklet.prototype.addModule;
    window.Worklet.prototype.addModule = function(url, options) {
      if (!ok(url, http)) { refused('worklet'); return Promise.reject(new DOMException('blocked', 'SecurityError')); }
      return add.call(this, url, options);
    };
  }
  for (const name of ['RTCPeerConnection', 'webkitRTCPeerConnection']) {
    const Real = window[name];
    if (!Real) continue;
    const Denied = function() { refused(name); throw new DOMException('WebRTC is not available in this browser', 'SecurityError'); };
    Denied.prototype = Real.prototype;
    Denied.prototype.constructor = Denied;
    try { Object.defineProperty(window, name, {value: statics(Denied, Real), writable: true, configurable: true}); } catch (e) { window[name] = Denied; }
  }
  if (navigator.sendBeacon) {
    const send = function(url, data) {
      if (!ok(url, http)) { refused('sendBeacon'); return false; }
      try {
        // fetch is paused by the submit hold, where the request and
        // what it carries can be shown to the person.
        fetch(url, {method: 'POST', body: data, credentials: 'include', keepalive: true});
        return true;
      } catch (e) { return false; }
    };
    try { Object.defineProperty(Navigator.prototype, 'sendBeacon', {value: send, writable: true, configurable: true}); } catch (e) {}
    try { Object.defineProperty(navigator, 'sendBeacon', {value: send, writable: true, configurable: true}); } catch (e) {}
  }
})();`
