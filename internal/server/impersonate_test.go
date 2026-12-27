package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/guillaume-gambs/aliment/internal/auth"
)

func TestImpersonation(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob") // user 2
	anon.addUser(admin, "eve")        // user 3
	admin.do("POST", "/api/users", obj{"username": "boss", "password": "boss-password", "role": "admin", "admin_password": "admin-password"}, 201, nil)
	boss := anon.login("boss", "boss-password")
	pw := obj{"password": "admin-password"}
	who := func(c *client) (me struct {
		Username       string
		Role           string
		ImpersonatedBy string `json:"impersonated_by"`
	}) {
		t.Helper()
		c.do("GET", "/api/me", nil, 200, &me)
		return me
	}

	anon.do("POST", "/api/users/3/impersonate", pw, 401, nil)
	bob.do("POST", "/api/users/3/impersonate", obj{"password": "bob-password"}, 403, nil)
	admin.do("POST", "/api/users/2/impersonate", obj{"password": "wrong"}, 403, nil)
	admin.do("POST", "/api/users/2/impersonate", obj{}, 403, nil)
	admin.do("POST", "/api/users/1/impersonate", pw, 409, nil)  // oneself
	admin.do("POST", "/api/users/4/impersonate", pw, 409, nil)  // another admin
	admin.do("POST", "/api/users/99/impersonate", pw, 409, nil) // nobody
	if who(admin).Username != "admin" {
		t.Fatal("a refused request changed the user")
	}

	admin.do("POST", "/api/users/2/impersonate", pw, 204, nil)
	if me := who(admin); me.Username != "bob" || me.Role != "editor" || me.ImpersonatedBy != "admin" {
		t.Fatalf("me = %+v", me)
	}
	if me := who(bob); me.ImpersonatedBy != "" {
		t.Fatal("bob's own session is affected")
	}
	// The rights of the user, not those of the admin; no chaining.
	for _, path := range []string{"/api/users", "/api/logs", "/api/registrations", "/api/admin/guide"} {
		admin.do("GET", path, nil, 403, nil)
	}
	admin.do("POST", "/api/users/3/impersonate", pw, 403, nil)
	admin.do("PUT", "/api/foods/1/rating", obj{"profile": "eve", "rating": 5}, 404, nil)
	// What only bob may decide, even with his password.
	admin.do("PUT", "/api/settings", obj{"name": "Bob", "public": true}, 403, nil)
	admin.do("PUT", "/api/email", obj{"email": "x@example.org", "password": "bob-password"}, 403, nil)
	admin.do("POST", "/api/password", obj{"current": "bob-password", "new": "hacked-password"}, 403, nil)
	admin.do("POST", "/api/friends", obj{"username": "eve"}, 403, nil)
	admin.do("POST", "/api/families", obj{"name": "F"}, 403, nil)
	admin.do("GET", "/api/export", nil, 403, nil)
	admin.do("HEAD", "/api/export", nil, 403, nil)
	// Allowed, under the admin's name.
	admin.do("PUT", "/api/foods/1/rating", obj{"profile": "bob", "rating": 5}, 200, nil)
	var history []struct {
		ChangedBy string `json:"changed_by"`
	}
	bob.do("GET", "/api/profiles/bob/history", nil, 200, &history)
	if len(history) != 1 || history[0].ChangedBy != "admin" {
		t.Fatalf("history = %+v", history)
	}
	admin.do("POST", "/api/suggestions", obj{"name": "Durian", "category": "Fruit"}, 201, nil)

	admin.do("POST", "/api/impersonation/stop", nil, 204, nil)
	if who(admin).Username != "admin" {
		t.Fatal("still impersonating")
	}
	var logs struct{ Events []loggedEvent }
	admin.do("GET", "/api/logs", nil, 200, &logs)
	all := ""
	for _, e := range logs.Events {
		all += e.Message + "\n"
	}
	for _, want := range []string{"admin a pris la place de bob", "admin a rendu la place de bob", "bob a suggéré « Durian » (par admin)"} {
		if !strings.Contains(all, want) {
			t.Errorf("not logged: %s\n%s", want, all)
		}
	}

	// It ends with time, with the suspension of the user, and of the admin.
	start := func() {
		t.Helper()
		admin.do("POST", "/api/users/2/impersonate", pw, 204, nil)
	}
	start()
	if _, err := anon.db.Exec(`UPDATE sessions SET acting_until = datetime('now', '-1 second') WHERE acting_as = 2`); err != nil {
		t.Fatal(err)
	}
	if who(admin).Username != "admin" {
		t.Fatal("outlived its deadline")
	}
	start()
	boss.do("POST", "/api/users/2/suspend", nil, 204, nil)
	if who(admin).Username != "admin" {
		t.Fatal("outlived the suspension of the user")
	}
	admin.do("POST", "/api/users/2/impersonate", pw, 409, nil)
	boss.do("POST", "/api/users/2/reactivate", nil, 204, nil)
	start()
	boss.do("POST", "/api/users/1/suspend", nil, 204, nil)
	admin.do("GET", "/api/me", nil, 401, nil)
}

func TestSessionTokensAreHashed(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	var id string
	if err := anon.db.QueryRow(`SELECT id FROM sessions`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id == admin.cookie.Value || id != auth.HashToken(admin.cookie.Value) {
		t.Fatalf("stored session id = %q", id)
	}
	// What the database holds is not a valid cookie.
	stolen := *admin.cookie
	stolen.Value = id
	(&client{t: t, handler: anon.handler, cookie: &stolen}).do("GET", "/api/me", nil, 401, nil)
}

func TestOtherSitesAreRefused(t *testing.T) {
	admin := newTestApp(t).login("admin", "admin-password")
	for site, want := range map[string]int{"cross-site": 403, "same-site": 403, "same-origin": 204} {
		req := httptest.NewRequest("POST", "/api/logout", nil)
		req.Header.Set("Sec-Fetch-Site", site)
		req.AddCookie(admin.cookie)
		rec := httptest.NewRecorder()
		admin.handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%s: got %d, want %d", site, rec.Code, want)
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: no security headers", site)
		}
	}
}
