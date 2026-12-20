package browser

import (
	"encoding/json"
	"testing"

	"git.buetow.org/assistants/internal/browser/cdp"
)

// evalJS runs a script in the chat's page and returns its string
// value. It is how a test can look at the page's own APIs.
func evalJS(t *testing.T, c *chatT, expression string) string {
	t.Helper()
	tb := c.m.chats[c.id].tab
	if tb == nil {
		t.Fatal("the chat has no tab")
	}
	var out struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
		Exception json.RawMessage `json:"exceptionDetails"`
	}
	if err := tb.p.conn.Call(tb.session, "Runtime.evaluate", cdp.M{
		"expression": expression, "returnByValue": true, "awaitPromise": true,
	}, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Exception) > 0 {
		t.Fatalf("script: %s", out.Exception)
	}
	return out.Result.Value
}

// The guard as it is in a normal pod: no allow-listed host. The APIs it
// wraps must not hand the page the native constructor or function back.
func TestGuardWithEmptyAllowList(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/")
	evalJS(t, c, pageGuard(nil))
	answer := evalJS(t, c, `(async function(){
  const r = {};
  try { r.wsCtor = WebSocket.prototype.constructor === WebSocket; } catch (e) { r.wsCtor = String(e); }
  try { r.workerCtor = Worker.prototype.constructor === Worker; } catch (e) { r.workerCtor = String(e); }
  try { r.wsParent = Object.getPrototypeOf(WebSocket.prototype).constructor === WebSocket; } catch (e) { r.wsParent = String(e); }
  try { r.workerParent = Object.getPrototypeOf(Worker.prototype).constructor === Worker; } catch (e) { r.workerParent = String(e); }
  try { r.beaconProto = Navigator.prototype.sendBeacon.call(navigator, 'http://127.0.0.1:1/x', 'x'); } catch (e) { r.beaconProto = String(e); }
  try { r.beaconOwn = navigator.sendBeacon('http://127.0.0.1:1/x', 'x'); } catch (e) { r.beaconOwn = String(e); }
  try { const w = new WebSocket('ws://127.0.0.1:1/x'); r.ws = w.readyState; } catch (e) { r.ws = 'threw'; }
  try { new RTCPeerConnection(); r.rtc = 'made'; } catch (e) { r.rtc = 'blocked'; }
  r.worker = await new Promise(resolve => {
    let w;
    try { w = new Worker(URL.createObjectURL(new Blob(['postMessage("ran")']))); }
    catch (e) { resolve('blocked'); return; }
    const timer = setTimeout(() => resolve('blocked'), 250);
    w.onmessage = () => { clearTimeout(timer); resolve('ran'); };
  });
  return JSON.stringify(r);
})()`)
	var got map[string]any
	if err := json.Unmarshal([]byte(answer), &got); err != nil {
		t.Fatalf("answer %q: %v", answer, err)
	}
	if got["wsCtor"] != true || got["workerCtor"] != true {
		t.Errorf("the guard's constructors are not the ones the page sees: %+v", got)
	}
	if got["wsParent"] != false || got["workerParent"] != false {
		t.Errorf("a native constructor is reachable through the prototype parent: %+v", got)
	}
	if got["beaconProto"] != false || got["beaconOwn"] != false {
		t.Errorf("the native sendBeacon is reachable: %+v", got)
	}
	if got["ws"] != float64(3) || got["rtc"] != "blocked" || got["worker"] != "blocked" {
		t.Errorf("a blind channel was opened: %+v", got)
	}
}

func TestAboutBlankPopupIsDisconnected(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/popup")
	c.ok(Request{Action: "click", Ref: "Open about blank"})
	if got := evalJS(t, c, `String(window.blankPopupResult)`); got != "null" {
		t.Errorf("window.open returned %s, want null", got)
	}
}
