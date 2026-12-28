package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// A request whose body arrives slowly must not switch users halfway: checked as
// the admin, it must not run as the person impersonated meanwhile.
func TestImpersonationCannotRaceARequest(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	bob.do("POST", "/api/families", obj{"name": "Bobs"}, 201, nil)

	body, send := io.Pipe()
	req := httptest.NewRequest("PUT", "/api/families/1", body)
	req.AddCookie(admin.cookie)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		anon.handler.ServeHTTP(rec, req)
	}()
	fmt.Fprint(send, `{"name":`) // returns once the handler reads the body
	admin.do("POST", "/api/users/2/impersonate", obj{"password": "admin-password"}, 204, nil)
	fmt.Fprint(send, `"Hacked"}`)
	send.Close()
	<-done
	if rec.Code < 400 {
		t.Fatalf("the rename went through: %d", rec.Code)
	}
	var families []struct{ Name string }
	bob.do("GET", "/api/families", nil, 200, &families)
	if len(families) != 1 || families[0].Name != "Bobs" {
		t.Fatalf("families = %v", families)
	}
}

func TestSensitiveActionsAskForThePassword(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	wrong := obj{"password": "wrong"}
	admin.do("DELETE", "/api/users/2", nil, 400, nil)
	admin.do("DELETE", "/api/users/2", wrong, 403, nil)
	admin.do("POST", "/api/users/2/reset-password", wrong, 403, nil)
	admin.do("DELETE", "/api/logs?days=0", wrong, 403, nil)
	account := obj{"username": "thief", "password": "long-enough", "role": "admin"}
	admin.do("POST", "/api/users", account, 403, nil)
	account["admin_password"] = "admin-password"
	bob.do("POST", "/api/users", account, 403, nil)
	account["password"] = "x"
	admin.do("POST", "/api/users", account, 400, nil)
	bob.do("GET", "/api/me", nil, 200, nil) // untouched
}

func TestDeletedMemberDoesNotBlockHeadRequests(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob") // user 2
	eve := anon.addUser(admin, "eve") // user 3
	bob.do("POST", "/api/families", obj{"name": "F"}, 201, nil)
	bob.do("POST", "/api/families/1/members", obj{"username": "eve"}, 204, nil)
	eve.do("POST", "/api/families/1/accept", nil, 204, nil)
	ann := anon.addUser(admin, "ann") // user 4
	bob.do("POST", "/api/families/1/members", obj{"username": "ann"}, 204, nil)
	ann.do("POST", "/api/families/1/accept", nil, 204, nil)
	pw := obj{"password": "admin-password"}
	admin.do("DELETE", "/api/users/2", pw, 204, nil) // the head

	var me struct{ Profiles []profile }
	eve.do("GET", "/api/me", nil, 200, &me)
	ann.do("POST", "/api/families/1/head-request", obj{"member": me.Profiles[0].ID}, 204, nil)
	admin.do("DELETE", "/api/users/3", pw, 204, nil) // the candidate
	ann.do("GET", "/api/me", nil, 200, &me)
	ann.do("POST", "/api/families/1/head-request", obj{"member": me.Profiles[0].ID}, 204, nil)
}

func TestClientAddress(t *testing.T) {
	for _, tc := range []struct {
		remote, forwarded string
		trust             bool
		ip, network       string
	}{
		{"10.0.0.1:99", "", false, "10.0.0.1", "10.0.0.1"},
		{"10.0.0.1:99", "1.2.3.4", false, "10.0.0.1", "10.0.0.1"},
		{"10.0.0.1:99", "9.9.9.9, 1.2.3.4", true, "1.2.3.4", "1.2.3.4"}, // the first one can be forged
		{"10.0.0.1:99", "", true, "10.0.0.1", "10.0.0.1"},
		{"[2001:db8:1:2:3:4:5:6]:99", "", false, "2001:db8:1:2:3:4:5:6", "2001:db8:1:2::/64"},
		{"[fe80::1%eth0]:99", "", false, "fe80::1%eth0", "fe80::/64"},
	} {
		s := &Server{trustProxy: tc.trust}
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		if ip, network := s.clientIP(r), s.clientNetwork(r); ip != tc.ip || network != tc.network {
			t.Errorf("%+v: got %s and %s", tc, ip, network)
		}
	}
}

func TestLimiterTellsWhenToRetry(t *testing.T) {
	l := newLimiter("test", 1, time.Hour)
	l.take("k")
	l.hits["k"].reset = time.Now().Add(time.Minute)
	if ok, first, retry := l.take("k"); ok || !first || retry > time.Minute || retry < 50*time.Second {
		t.Fatalf("ok %v, first %v, retry %v", ok, first, retry)
	}
}

func TestExpiredSessionsArePurged(t *testing.T) {
	anon := newTestApp(t)
	old := anon.login("admin", "admin-password")
	if _, err := anon.db.Exec(`UPDATE sessions SET expires_at = datetime('now', '-1 minute')`); err != nil {
		t.Fatal(err)
	}
	old.do("GET", "/api/me", nil, 401, nil)
	anon.login("admin", "admin-password")
	var n int
	if err := anon.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d sessions left, %v", n, err)
	}
}

func TestHeadDoesNotUseTheDailyExport(t *testing.T) {
	anon := newTestApp(t)
	bob := anon.addUser(anon.login("admin", "admin-password"), "bob")
	bob.do("HEAD", "/api/export", nil, 405, nil)
	bob.do("GET", "/api/export", nil, 200, nil)
	bob.do("GET", "/api/export", nil, 429, nil)
}

func TestSuggestionsAndFriendsAreOwn(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob, eve := anon.addUser(admin, "bob"), anon.addUser(admin, "eve")
	bob.do("POST", "/api/suggestions", obj{"name": "Durian", "category": "Fruit"}, 201, nil)
	count := func(c *client, path string, want int) {
		t.Helper()
		var list []obj
		c.do("GET", path, nil, 200, &list)
		if len(list) != want {
			t.Errorf("%s: %v, want %d", path, list, want)
		}
	}
	count(bob, "/api/suggestions", 1)
	count(eve, "/api/suggestions", 0)
	count(admin, "/api/suggestions", 1)
	anon.do("GET", "/api/suggestions", nil, 401, nil)
	bob.do("POST", "/api/friends", obj{"username": "eve"}, 204, nil)
	count(bob, "/api/friends", 1)
	count(eve, "/api/friends", 1)
	count(anon.addUser(admin, "ann"), "/api/friends", 0)
}

func TestLogSearchIgnoresTheCaseOfAccents(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	anon.do("POST", "/api/login", obj{"username": "admin", "password": "wrong"}, 401, nil)
	var page struct{ Events []obj }
	for range 50 { // events are written in the background
		admin.do("GET", "/api/logs?q=%C3%A9chec", nil, 200, &page)
		if len(page.Events) == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("events = %v", page.Events)
}

func TestSeedFileIsNotServed(t *testing.T) {
	anon := newTestApp(t)
	for _, path := range []string{"/foods.json", "/.%2Ffoods.json", "/%2Ffoods.json", "/x%2F..%2Ffoods.json"} {
		rec := httptest.NewRecorder()
		anon.handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "rating") {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}

func TestCacheHeaders(t *testing.T) {
	anon := newTestApp(t)
	for path, want := range map[string]string{"/": "no-cache", "/api/foods": "no-store", "/api/me": "no-store"} {
		rec := httptest.NewRecorder()
		anon.handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if got := rec.Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control %q, want %q", path, got, want)
		}
	}
}

// A tab opened for an account must not act for the one logged in since.
func TestStaleTabIsRefused(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob") // user 2
	call := func(cookie *http.Cookie, account string) int {
		req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"name":"Bobby","public":false}`))
		req.Header.Set(accountHeader, account)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		anon.handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := []int{call(bob.cookie, "1"), call(nil, "2"), call(bob.cookie, "x"), call(bob.cookie, "2")}; fmt.Sprint(got) != "[401 401 401 204]" {
		t.Fatalf("got %v", got)
	}
}

func TestCandidateWhoLeavesDoesNotBlockHeadRequests(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	users := map[string]*client{}
	ids := map[string]int64{}
	for _, name := range []string{"bob", "eve", "ann"} { // users 2 to 4
		users[name] = anon.addUser(admin, name)
		var me struct{ Profiles []profile }
		users[name].do("GET", "/api/me", nil, 200, &me)
		ids[name] = me.Profiles[0].ID
	}
	users["bob"].do("POST", "/api/families", obj{"name": "F"}, 201, nil)
	for _, name := range []string{"eve", "ann"} {
		users["bob"].do("POST", "/api/families/1/members", obj{"username": name}, 204, nil)
		users[name].do("POST", "/api/families/1/accept", nil, 204, nil)
	}
	admin.do("POST", "/api/users/2/suspend", nil, 204, nil) // the head
	ask := func(name string, want int) {
		t.Helper()
		users["ann"].do("POST", "/api/families/1/head-request", obj{"member": ids[name]}, want, nil)
	}
	ask("eve", 204)
	ask("ann", 409)
	users["eve"].do("DELETE", fmt.Sprintf("/api/families/1/members/%d", ids["eve"]), nil, 204, nil)
	ask("ann", 204)
	// The head is back: nothing left to decide.
	admin.do("POST", "/api/users/2/reactivate", nil, 204, nil)
	var pending []struct{ ID int64 }
	admin.do("GET", "/api/head-requests", nil, 200, &pending)
	if len(pending) != 1 {
		t.Fatalf("pending = %v", pending)
	}
	admin.do("POST", fmt.Sprintf("/api/head-requests/%d/accept", pending[0].ID), nil, 409, nil)
	admin.do("POST", fmt.Sprintf("/api/head-requests/%d/reject", pending[0].ID), nil, 204, nil)
}

func TestSimultaneousSuggestionsAreNotDuplicated(t *testing.T) {
	anon := newTestApp(t)
	bob := anon.addUser(anon.login("admin", "admin-password"), "bob")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			req := httptest.NewRequest("POST", "/api/suggestions", strings.NewReader(`{"name":"Durian","category":"Fruit"}`))
			req.AddCookie(bob.cookie)
			anon.handler.ServeHTTP(httptest.NewRecorder(), req)
		})
	}
	wg.Wait()
	var list []obj
	bob.do("GET", "/api/suggestions", nil, 200, &list)
	if len(list) != 1 {
		t.Fatalf("%d suggestions", len(list))
	}
}
