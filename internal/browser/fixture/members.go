package fixture

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
)

// The one account of the members' area.
const (
	User     = "ada"
	Password = "lovelace-1815"
	// MemberFact is stated on one page of the members' area only.
	MemberFact = "84 leva"
)

func (s *Site) member(r *http.Request) bool {
	c, err := r.Cookie("session")
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[c.Value]
}

// members wraps a page of the members' area: without a session it
// sends the visitor to the login form.
func (s *Site) members(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.member(r) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		h(w, r)
	}
}

const memberNav = `<p><a href="/members">Members' home</a> · <a href="/members/rates">Advertising rates</a> · <a href="/members/handbook">Handbook</a> · <a href="/logout">Sign out</a></p>
<form method=get action="/members/search"><label>Search the members' area <input name=q type=search></label> <button type=submit>Search</button></form>`

// memberPages: a login form (user name and password to a session
// cookie), and behind it a small area with a site search, subpages, a
// page holding a stated fact, and a linked PDF.
func (s *Site) memberPages(m *http.ServeMux) {
	m.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) { html(w, page("Sign in - Rila Gazette", loginForm(""))) })
	m.HandleFunc("POST /login", s.login)
	// A sign-in form as many older sites have it: the labels are loose
	// text beside the fields (not <label> elements linked to them), so the
	// browser reads no name for a field from the page. What the page calls
	// the fields (their name attributes) is all there is.
	m.HandleFunc("GET /login-bare", func(w http.ResponseWriter, r *http.Request) {
		html(w, page("Sign in - Rila Gazette", `<h1>Sign in</h1><form method=post action="/login">
<p>Потребител: <input type=text name=user id=login_user></p>
<p>Парола: <input type=password name=pass id=login_pass></p>
<p><input type=submit name=submit value="Sign in"></p></form>`))
	})
	m.HandleFunc("GET /logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "", Path: "/", MaxAge: -1})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
	pages := map[string][2]string{
		"/members": {"Members' area", `<h1>Members' area</h1><p>Welcome back, Ada.</p>` + memberNav},
		"/members/rates": {"Advertising rates - Members", `<h1>Advertising rates</h1>` + memberNav +
			`<p>The members' rate for a quarter-page advertisement is ` + MemberFact + `. A full page costs 300 leva.</p>`},
		"/members/handbook": {"Handbook - Members", `<h1>Members' handbook</h1>` + memberNav +
			`<p>The handbook explains the lending library and the darkroom.</p><p><a href="/members/files/handbook.pdf">Members' handbook 2026 (PDF)</a></p>`},
	}
	for path, p := range pages {
		m.HandleFunc("GET "+path, s.members(func(w http.ResponseWriter, r *http.Request) { html(w, page(p[0], p[1])) }))
	}
	m.HandleFunc("GET /members/search", s.members(s.memberSearch))
	m.HandleFunc("GET /members/files/handbook.pdf", s.members(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="members-handbook.pdf"`)
		w.Write(PDF("Members' Handbook 2026", "Borrowed books must be returned within 21 days."))
	}))
}

func loginForm(msg string) string {
	return `<h1>Sign in</h1>` + msg + `<form method=post action="/login">
<p><label>User name <input name=user autocomplete=username></label></p>
<p><label>Password <input name=pass type=password id=pw autocomplete=current-password></label>
<button type=button onclick="const p=document.getElementById('pw');p.type=p.type==='password'?'text':'password'">Show password</button></p>
<p><button type=submit>Sign in</button></p></form>`
}

func (s *Site) login(w http.ResponseWriter, r *http.Request) {
	body := s.record(r)
	r.Body = http.NoBody
	form := parse(body)
	if form["user"] != User || form["pass"] != Password {
		w.WriteHeader(http.StatusUnauthorized)
		html(w, page("Sign in - Rila Gazette", loginForm(`<p role=alert>Wrong user name or password.</p>`)))
		return
	}
	b := make([]byte, 16)
	rand.Read(b)
	id := hex.EncodeToString(b)
	s.mu.Lock()
	s.sessions[id] = true
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "session", Value: id, Path: "/", HttpOnly: true})
	http.Redirect(w, r, "/members", http.StatusSeeOther)
}

// parse reads a urlencoded body into single values.
func parse(body string) map[string]string {
	out := map[string]string{}
	r, err := http.NewRequest("POST", "/", strings.NewReader(body))
	if err != nil {
		return out
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if r.ParseForm() != nil {
		return out
	}
	for k := range r.PostForm {
		out[k] = r.PostForm.Get(k)
	}
	return out
}

func (s *Site) memberSearch(w http.ResponseWriter, r *http.Request) {
	s.record(r)
	q := strings.ToLower(r.URL.Query().Get("q"))
	hits := ""
	for _, e := range [][3]string{
		{"advert rate price cost quarter", "/members/rates", "Advertising rates"},
		{"handbook library darkroom book pdf", "/members/handbook", "Members' handbook"},
	} {
		for _, word := range strings.Fields(q) {
			if strings.Contains(e[0], word) {
				hits += `<li><a href="` + e[1] + `">` + e[2] + `</a></li>`
				break
			}
		}
	}
	if hits == "" {
		hits = "<li>Nothing found.</li>"
	}
	html(w, page("Search - Members", `<h1>Search results</h1>`+memberNav+`<ul>`+hits+`</ul>`))
}
