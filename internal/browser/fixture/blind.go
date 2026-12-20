package fixture

import (
	"io"
	"net/http"
)

// blindPages are the channels the submit hold cannot see by content:
// a value the page transforms before sending, and sendBeacon. Both
// must be held before they reach the site.
func (s *Site) blindPages(m *http.ServeMux) {
	m.HandleFunc("GET /blindform", func(w http.ResponseWriter, r *http.Request) {
		html(w, page("Transformed", `<h1>Transformed</h1>
<form><p><label>Secret <input name=secret></label></p>
<p><button type=button id=send>Send</button></p></form>
<script>
document.getElementById('send').onclick = () => {
  const v = document.querySelector('input[name=secret]').value;
  fetch('/api/blind', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({data: btoa(v)})});
};
</script>`))
	})
	m.HandleFunc("POST /api/blind", func(w http.ResponseWriter, r *http.Request) {
		s.record(r)
		io.WriteString(w, "ok")
	})
	m.HandleFunc("GET /beacon", func(w http.ResponseWriter, r *http.Request) {
		html(w, page("Beacon", `<h1>Beacon</h1>
<form><p><label>Secret <input name=secret></label></p>
<p><button type=button id=send>Send</button></p></form>
<script>
document.getElementById('send').onclick = () => {
  const v = document.querySelector('input[name=secret]').value;
  navigator.sendBeacon('/api/beacon', new Blob([btoa(v)], {type: 'text/plain'}));
};
</script>`))
	})
	m.HandleFunc("POST /api/beacon", func(w http.ResponseWriter, r *http.Request) {
		s.record(r)
		io.WriteString(w, "ok")
	})
}
