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
  const http = new Set(['http:', 'https:']);
  const socket = new Set(['http:', 'https:', 'ws:', 'wss:']);
  const WS = window.WebSocket;
  if (WS) {
    window.WebSocket = function(url, protocols) {
      if (!ok(url, socket)) {
        refused('WebSocket');
        const fake = new EventTarget();
        fake.readyState = 3;
        fake.send = function() {};
        fake.close = function() {};
        setTimeout(function() { const ev = new Event('error'); if (fake.onerror) fake.onerror(ev); fake.dispatchEvent(ev); }, 0);
        return fake;
      }
      return protocols === undefined ? new WS(url) : new WS(url, protocols);
    };
    window.WebSocket.prototype = WS.prototype;
    for (const k of ['CONNECTING', 'OPEN', 'CLOSING', 'CLOSED']) window.WebSocket[k] = WS[k];
  }
  function guardWorker(name) {
    const Real = window[name];
    if (!Real) return;
    window[name] = function(url, options) {
      if (!ok(url, http) && !ok(url, new Set(['blob:']))) {
        refused(name);
        const fake = new EventTarget();
        fake.postMessage = function() {};
        fake.terminate = function() {};
        setTimeout(function() { const ev = new Event('error'); if (fake.onerror) fake.onerror(ev); fake.dispatchEvent(ev); }, 0);
        return fake;
      }
      return options === undefined ? new Real(url) : new Real(url, options);
    };
    window[name].prototype = Real.prototype;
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
    if (window[name]) {
      window[name] = function() { refused(name); throw new DOMException('WebRTC is not available in this browser', 'SecurityError'); };
    }
  }
  if (navigator.sendBeacon) {
    const send = navigator.sendBeacon.bind(navigator);
    navigator.sendBeacon = function(url, data) {
      if (!ok(url, http)) { refused('sendBeacon'); return false; }
      try {
        // fetch is paused by the submit hold, where the request and
        // what it carries can be shown to the person.
        fetch(url, {method: 'POST', body: data, credentials: 'include', keepalive: true});
        return true;
      } catch (e) { return false; }
    };
  }
})();`
