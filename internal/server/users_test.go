package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"testing"
)

func TestUserManagement(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	eve := anon.addUser(admin, "eve")
	creds := obj{"username": "bob", "password": "bob-password"}
	bob.do("PUT", "/api/foods/1/rating", obj{"profile": "bob", "rating": 5}, 200, nil)
	eve.do("GET", "/api/me", nil, 200, nil)

	bob.do("GET", "/api/users", nil, 403, nil)
	bob.do("POST", "/api/users/3/suspend", nil, 403, nil)
	bob.do("POST", "/api/users/3/reset-password", nil, 403, nil)
	bob.do("DELETE", "/api/users/3", nil, 403, nil)
	admin.do("POST", "/api/users/1/suspend", nil, 409, nil) // self
	admin.do("DELETE", "/api/users/1", obj{"password": "admin-password"}, 409, nil)
	admin.do("DELETE", "/api/users/99", obj{"password": "admin-password"}, 404, nil)

	admin.do("POST", "/api/users/2/suspend", nil, 204, nil)
	bob.do("GET", "/api/me", nil, 401, nil) // the open session is closed
	anon.do("POST", "/api/login", creds, 423, nil)
	var users []struct {
		Username  string
		Suspended bool
		Ratings   int
	}
	admin.do("GET", "/api/users", nil, 200, &users)
	if len(users) != 3 || users[1].Username != "bob" || !users[1].Suspended || users[1].Ratings != 1 {
		t.Fatalf("users = %+v", users)
	}
	admin.do("POST", "/api/users/2/reactivate", nil, 204, nil)
	bob = anon.login("bob", "bob-password")

	// Bob locks his name from another address; the reset must lift that.
	elsewhere := &client{t: t, handler: anon.handler, ip: "10.0.0.9"}
	for range 5 {
		elsewhere.do("POST", "/api/login", obj{"username": "bob", "password": "forgotten"}, 401, nil)
	}
	anon.do("POST", "/api/login", creds, 429, nil)
	var reset struct{ Password string }
	admin.do("POST", "/api/users/2/reset-password", obj{"password": "admin-password"}, 200, &reset)
	bob.do("GET", "/api/me", nil, 401, nil)
	anon.do("POST", "/api/login", creds, 401, nil)
	anon.login("bob", reset.Password)

	admin.do("DELETE", "/api/users/2", obj{"password": "admin-password"}, 204, nil)
	anon.do("POST", "/api/login", obj{"username": "bob", "password": reset.Password}, 401, nil)
	admin.do("GET", "/api/users", nil, 200, &users)
	if len(users) != 2 { // admin, eve
		t.Fatalf("users = %+v", users)
	}
}

func TestChangePassword(t *testing.T) {
	anon := newTestApp(t)
	first := anon.login("admin", "admin-password")
	other := anon.login("admin", "admin-password")
	first.do("POST", "/api/password", obj{"current": "wrong", "new": "new-password"}, 403, nil)
	first.do("POST", "/api/password", obj{"current": "admin-password", "new": "short"}, 400, nil)
	first.do("POST", "/api/password", obj{"current": "admin-password", "new": "new-password"}, 204, nil)
	first.do("GET", "/api/me", nil, 200, nil)
	other.do("GET", "/api/me", nil, 401, nil)
	anon.login("admin", "new-password")
}

func TestExport(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	bob.do("PUT", "/api/foods/1/rating", obj{"profile": "bob", "rating": 5}, 200, nil)

	var body []byte
	bob.do("GET", "/api/export", nil, 200, &body)
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || len(zr.File) != 2 || zr.File[0].Name != "bob.json" || zr.File[1].Name != "bob.csv" {
		t.Fatalf("archive: %v, %v", zr, err)
	}
	f, err := zr.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Ratings, History, Suggestions []obj }
	if err := json.NewDecoder(f).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Ratings) != 1 || len(out.History) != 1 || out.Suggestions == nil {
		t.Fatalf("export = %+v", out)
	}
	bob.do("GET", "/api/export", nil, 429, nil)   // one a day
	admin.do("GET", "/api/export", nil, 404, nil) // no profile
	anon.do("GET", "/api/export", nil, 401, nil)
	if got := csvCell(`=1+"a"`); got != `"'=1+""a"""` {
		t.Fatalf("csvCell = %s", got)
	}
}

func TestAPIRateLimit(t *testing.T) {
	anon := newTestApp(t)
	for range 600 {
		anon.do("GET", "/api/categories", nil, 200, nil)
	}
	anon.do("GET", "/api/categories", nil, 429, nil)
	anon.do("GET", "/api/healthz", nil, 200, nil)
}

func TestRequestHistory(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	anon.do("POST", "/api/register", obj{"username": "spam", "email": "spam@example.org", "password": "spam-password", "display_name": "Spam"}, 201, nil)
	admin.do("POST", "/api/registrations/3/reject", nil, 204, nil)
	bob.do("POST", "/api/suggestions", obj{"name": "Durian", "category": "Fruit"}, 201, nil)
	admin.do("POST", "/api/suggestions/1/reject", nil, 204, nil)
	anon.do("POST", "/api/register", obj{"username": "late", "email": "late@example.org", "password": "late-password", "display_name": "Late"}, 201, nil)
	admin.do("DELETE", "/api/users/2", obj{"password": "admin-password"}, 204, nil) // the log outlives the account

	bob.do("GET", "/api/requests/history", nil, 401, nil)
	var list []processedRequest
	admin.do("GET", "/api/requests/history", nil, 200, &list)
	got := map[string]string{}
	for _, q := range list {
		got[q.Kind+" "+q.Name] = q.Status + " by " + q.ReviewedBy
	}
	if len(list) != 3 || got["account bob"] != "accepted by admin" ||
		got["account Spam"] != "rejected by admin" || got["suggestion Durian"] != "rejected by admin" {
		t.Fatalf("history = %+v", list)
	}
}
