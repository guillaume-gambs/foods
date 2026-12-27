package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guillaume-gambs/aliment/internal/auth"
	"github.com/guillaume-gambs/aliment/internal/db"
	"github.com/guillaume-gambs/aliment/internal/seed"
)

type client struct {
	t       *testing.T
	handler http.Handler
	cookie  *http.Cookie
	ip      string // optional, for the per-IP limits
	db      *sql.DB
}

func newTestApp(t *testing.T) *client {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := seed.FromFoodsJSON(conn); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.EnsureAdmin(conn, "admin", "admin-password"); err != nil {
		t.Fatal(err)
	}
	return &client{t: t, db: conn, handler: New(conn, t.TempDir(), false, false).Handler()}
}

// do sends a request, checks the status and decodes the answer into out.
func (c *client) do(method, path string, body any, want int, out any) {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	if c.ip != "" {
		req.RemoteAddr = c.ip + ":1234"
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	if rec.Code != want {
		c.t.Fatalf("%s %s: got %d, want %d (%s)", method, path, rec.Code, want, rec.Body)
	}
	if want == http.StatusCreated && !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		c.t.Errorf("%s %s: content type %q", method, path, rec.Header().Get("Content-Type"))
	}
	if raw, ok := out.(*[]byte); ok {
		*raw = rec.Body.Bytes()
	} else if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			c.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == sessionCookie {
			c.cookie = ck
		}
	}
}

type obj = map[string]any

func (c *client) login(username, password string) *client {
	c.t.Helper()
	n := &client{t: c.t, handler: c.handler, ip: c.ip}
	n.do("POST", "/api/login", obj{"username": username, "password": password}, 200, nil)
	return n
}

// addUser registers and approves an account.
func (c *client) addUser(admin *client, name string) *client {
	c.t.Helper()
	c.do("POST", "/api/register", obj{"username": name, "email": name + "@example.org", "password": name + "-password", "display_name": name}, 201, nil)
	var pending []struct{ ID json.Number }
	admin.do("GET", "/api/registrations", nil, 200, &pending)
	if len(pending) != 1 {
		c.t.Fatalf("pending = %v", pending)
	}
	admin.do("POST", "/api/registrations/"+pending[0].ID.String()+"/approve", nil, 200, nil)
	return c.login(name, name+"-password")
}

func TestRegistrationNeedsApproval(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	creds := obj{"username": "Bob", "password": "bob-password"}

	anon.do("POST", "/api/register", obj{"username": "bob", "email": "bob@example.org", "password": "short", "display_name": "Bob"}, 400, nil)
	anon.do("POST", "/api/register", obj{"username": "bob", "email": "bob@example.org", "password": "bob-password", "display_name": "Bob"}, 201, nil)
	anon.do("POST", "/api/register", obj{"username": "BOB", "email": "BOB@example.org", "password": "bob-password", "display_name": "Bob"}, 409, nil)
	anon.do("POST", "/api/login", creds, 403, nil)
	anon.do("GET", "/api/registrations", nil, 401, nil)
	admin.do("POST", "/api/registrations/2/approve", nil, 200, nil)
	admin.do("POST", "/api/registrations/2/approve", nil, 404, nil)
	admin.do("POST", "/api/registrations/1/reject", nil, 404, nil) // active account: untouched

	bob := &client{t: t, handler: anon.handler}
	bob.do("POST", "/api/login", creds, 200, nil)
	var me struct{ Profiles []profile }
	bob.do("GET", "/api/me", nil, 200, &me)
	if len(me.Profiles) != 1 || me.Profiles[0].Slug != "bob" {
		t.Fatalf("profiles = %v", me.Profiles)
	}
	bob.do("GET", "/api/registrations", nil, 403, nil)
}

func TestApprovalAvoidsTakenSlug(t *testing.T) {
	anon := newTestApp(t)
	user := anon.addUser(anon.login("admin", "admin-password"), "guillaume")
	var me struct{ Profiles []profile }
	user.do("GET", "/api/me", nil, 200, &me)
	if len(me.Profiles) != 1 || me.Profiles[0].Slug != "guillaume-2" {
		t.Fatalf("profiles = %v", me.Profiles)
	}
}

func TestRatingPermissionsAndHistory(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")

	rate := func(c *client, profile string, rating any, want int) {
		t.Helper()
		c.do("PUT", "/api/foods/1/rating", obj{"profile": profile, "rating": rating}, want, nil)
	}
	rate(anon, "bob", 3, 401)
	rate(bob, "guillaume", 3, 404)
	rate(bob, "nobody", 3, 404)
	rate(bob, "bob", 6, 400)
	rate(bob, "bob", 3, 200)
	rate(bob, "bob", 3, 200)   // unchanged: not logged
	rate(admin, "bob", 0, 404) // an admin must impersonate
	rate(bob, "bob", 0, 200)
	rate(bob, "bob", nil, 204)

	var history []struct {
		Old, New  *int
		ChangedBy string `json:"changed_by"`
	}
	bob.do("GET", "/api/profiles/bob/history", nil, 200, &history)
	if len(history) != 3 {
		t.Fatalf("got %d entries, want 3", len(history))
	}
	if history[0].New != nil || *history[0].Old != 0 || history[1].ChangedBy != "bob" ||
		*history[1].Old != 3 || *history[1].New != 0 || history[2].Old != nil {
		t.Fatalf("history = %+v", history)
	}
	anon.do("GET", "/api/profiles/bob/history", nil, 401, nil)
	bob.do("GET", "/api/profiles/guillaume/history", nil, 404, nil)
	admin.do("GET", "/api/profiles/bob/history", nil, 404, nil) // private, even for an admin
}

func TestSuggestions(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	durian := obj{"name": "Durian", "category": "Exotique", "description": ""}

	anon.do("POST", "/api/suggestions", durian, 401, nil)
	bob.do("POST", "/api/suggestions", obj{"name": "ABRICOT", "category": "Fruit"}, 409, nil)
	bob.do("POST", "/api/suggestions", durian, 201, nil)
	bob.do("POST", "/api/suggestions", durian, 409, nil)
	bob.do("POST", "/api/suggestions/1/accept", nil, 403, nil)
	admin.do("POST", "/api/suggestions/1/accept", nil, 204, nil)
	admin.do("POST", "/api/suggestions/1/reject", nil, 404, nil)

	var foods []obj
	anon.do("GET", "/api/foods", nil, 200, &foods)
	for _, f := range foods {
		if f["name"] == "Durian" && f["category"] == "Exotique" && f["rating"] == "" {
			return
		}
	}
	t.Fatal("accepted food is not in the catalog")
}

func TestCompare(t *testing.T) {
	anon := newTestApp(t)
	bob := anon.addUser(anon.login("admin", "admin-password"), "bob")
	bob.do("PUT", "/api/foods/1/rating", obj{"profile": "bob", "rating": 0}, 200, nil)
	var cmp struct {
		Profiles []profile
		Foods    []struct {
			ID      int64
			Ratings []*int
		}
	}
	bob.do("GET", "/api/compare?profiles=bob,guillaume", nil, 200, &cmp)
	found := false
	for _, f := range cmp.Foods {
		if f.ID == 1 {
			found = f.Ratings[0] != nil && *f.Ratings[0] == 0
		}
	}
	if !found || cmp.Profiles[0].Slug != "bob" {
		t.Fatal("ratings do not follow the requested profile order")
	}
	bob.do("GET", "/api/compare?profiles=bob,bob", nil, 400, nil)
	bob.do("GET", "/api/compare?profiles=bob,nobody", nil, 404, nil)
}

func TestEmail(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	reg := func(username, email string, want int) {
		t.Helper()
		anon.do("POST", "/api/register", obj{"username": username, "email": email,
			"password": "some-password", "display_name": "X"}, want, nil)
	}
	for _, email := range []string{"", "eve", "eve@localhost", "Eve <eve@example.org>", "a@b.c, d@e.f"} {
		reg("eve", email, 400)
	}
	reg("eve", "BOB@example.org", 409)

	anon.login(" Bob@Example.org ", "bob-password")
	set := func(c *client, email, password string, want int) {
		t.Helper()
		c.do("PUT", "/api/email", obj{"email": email, "password": password}, want, nil)
	}
	set(anon, "x@example.org", "x", 401)
	set(bob, "new@example.org", "wrong", 403)
	set(bob, "new", "bob-password", 400)
	set(bob, "New@example.org", "bob-password", 204)
	set(admin, "new@example.org", "admin-password", 409)
	anon.do("POST", "/api/login", obj{"username": "bob@example.org", "password": "bob-password"}, 401, nil)
	var me struct{ Email string }
	bob.do("GET", "/api/me", nil, 200, &me)
	if me.Email != "new@example.org" {
		t.Fatalf("email = %q", me.Email)
	}

	// Trying both names of an account does not double the attempts.
	for i, name := range []string{"bob", "new@example.org", "BOB", "new@example.org", "bob"} {
		c := &client{t: t, handler: anon.handler, ip: fmt.Sprintf("10.0.2.%d", i)}
		c.do("POST", "/api/login", obj{"username": name, "password": "wrong"}, 401, nil)
	}
	last := &client{t: t, handler: anon.handler, ip: "10.0.2.9"}
	last.do("POST", "/api/login", obj{"username": "new@example.org", "password": "bob-password"}, 429, nil)
}

func TestAdminAddsFood(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	add := func(c *client, name, category string, want int) {
		t.Helper()
		c.do("POST", "/api/foods", obj{"name": name, "category": category}, want, nil)
	}
	add(anon, "Durian", "Fruit", 401)
	add(bob, "Durian", "Fruit", 403)
	add(admin, " ", "Fruit", 400)
	add(admin, "Durian", "", 400)
	add(admin, "abricot", "Fruit", 409)
	add(admin, " Durian ", "FRUIT", 201)
	add(admin, "Kvas", "Boisson fermentée", 201)

	var foods []obj
	anon.do("GET", "/api/foods", nil, 200, &foods)
	got := map[string]string{}
	for _, f := range foods {
		got[f["name"].(string)] = f["category"].(string)
	}
	if got["Durian"] != "Fruit" || got["Kvas"] != "Boisson fermentée" {
		t.Fatalf("Durian in %q, Kvas in %q", got["Durian"], got["Kvas"])
	}
}

func TestLoginRateLimit(t *testing.T) {
	anon := newTestApp(t)
	from := func(ip, username, password string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/login",
			strings.NewReader(`{"username":"`+username+`","password":"`+password+`"}`))
		req.RemoteAddr = ip + ":1234"
		rec := httptest.NewRecorder()
		anon.handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s from %s: got %d, want %d", username, ip, rec.Code, want)
		}
	}
	for range 7 {
		from("10.0.0.1", "admin", "admin-password", 200) // successes are not counted
	}
	for _, name := range []string{"a", "b", "c", "d", "e"} { // one IP, several users
		from("10.0.0.1", name, "wrong", 401)
	}
	from("10.0.0.1", "admin", "admin-password", 429)
	from("10.0.0.2", "admin", "admin-password", 200)
	for _, ip := range []string{"10.0.1.1", "10.0.1.2", "10.0.1.3", "10.0.1.4", "10.0.1.5"} { // one user, several IPs
		from(ip, "Admin", "wrong", 401)
	}
	from("10.0.1.6", "admin", "admin-password", 429)
}

func TestRegistrationRateLimit(t *testing.T) {
	anon := newTestApp(t)
	for _, name := range []string{"aaa", "bbb", "ccc", "ddd", "eee"} {
		anon.do("POST", "/api/register", obj{"username": name, "email": name + "@example.org", "password": "some-password", "display_name": name}, 201, nil)
	}
	anon.do("POST", "/api/register", obj{"username": "fff", "email": "fff@example.org", "password": "some-password", "display_name": "f"}, 429, nil)
}
