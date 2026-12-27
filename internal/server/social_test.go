package server

import (
	"fmt"
	"strings"
	"testing"
)

// sees reports whether c may read the list of slug.
func (c *client) sees(slug string, want bool) {
	c.t.Helper()
	code := 404
	if want {
		code = 200
	}
	c.do("GET", "/api/foods?profile="+slug, nil, code, nil)
	var list []visibleProfile
	c.do("GET", "/api/profiles", nil, 200, &list)
	found := false
	for _, p := range list {
		found = found || p.Slug == slug
	}
	if found != want {
		c.t.Fatalf("%s listed = %v, want %v", slug, found, want)
	}
}

func (c *client) profileID() int64 {
	c.t.Helper()
	var me struct{ Profiles []profile }
	c.do("GET", "/api/me", nil, 200, &me)
	return me.Profiles[0].ID
}

func TestListsArePrivateByDefault(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	eve := anon.addUser(admin, "eve")

	anon.sees("guillaume", true) // the site is about his list
	bob.sees("bob", true)
	for _, c := range []*client{anon, admin, eve} {
		c.sees("bob", false)
	}
	eve.do("GET", "/api/compare?profiles=eve,bob", nil, 404, nil)
	anon.do("GET", "/foods.json", nil, 404, nil) // the seed file holds ratings too

	admin.do("PUT", "/api/settings", obj{"name": "Admin", "public": true}, 403, nil) // no profile
	bob.do("PUT", "/api/settings", obj{"name": " ", "public": true}, 400, nil)
	bob.do("PUT", "/api/settings", obj{"name": "Bobby", "public": true}, 204, nil)
	anon.sees("bob", true)
	eve.do("GET", "/api/compare?profiles=eve,bob", nil, 200, nil)
	bob.do("PUT", "/api/settings", obj{"name": "Bobby", "public": false}, 204, nil)
	anon.sees("bob", false)
}

func TestFriends(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	eve := anon.addUser(admin, "eve")
	bobID := bob.profileID()

	anon.do("POST", "/api/friends", obj{"username": "bob"}, 401, nil)
	bob.do("POST", "/api/friends", obj{"username": "nobody"}, 404, nil)
	bob.do("POST", "/api/friends", obj{"username": "bob"}, 400, nil)
	bob.do("POST", "/api/friends", obj{"username": "Eve"}, 204, nil)
	bob.do("POST", "/api/friends", obj{"username": "eve"}, 409, nil)
	bob.do("POST", fmt.Sprintf("/api/friends/%d/accept", eve.profileID()), nil, 404, nil) // cannot accept for her
	bob.sees("eve", false)
	eve.sees("bob", false)

	eve.do("POST", fmt.Sprintf("/api/friends/%d/accept", bobID), nil, 204, nil)
	bob.sees("eve", true)
	eve.sees("bob", true)
	eve.do("DELETE", fmt.Sprintf("/api/friends/%d", bobID), nil, 204, nil)
	bob.sees("eve", false)

	// Asking someone who already asked is accepting.
	bob.do("POST", "/api/friends", obj{"username": "eve"}, 204, nil)
	eve.do("POST", "/api/friends", obj{"username": "bob"}, 204, nil)
	bob.sees("eve", true)
}

func TestGameRecords(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	eve := anon.addUser(admin, "eve")
	save := func(c *client, slug string, streak, want int) {
		t.Helper()
		c.do("POST", "/api/records", obj{"profile": slug, "streak": streak}, want, nil)
	}
	expect := func(c *client, want string) {
		t.Helper()
		var board recordBoard
		c.do("GET", "/api/records?profile=guillaume", nil, 200, &board)
		if got := fmt.Sprint(board); got != want {
			t.Fatalf("records = %s, want %s", got, want)
		}
	}
	var board recordBoard
	save(anon, "guillaume", 3, 401)
	save(admin, "guillaume", 3, 403) // no profile
	save(bob, "guillaume", 0, 400)
	save(bob, "bob", 3, 404) // one's own list
	save(bob, "eve", 3, 404) // a private one
	bob.do("GET", "/api/records?profile=eve", nil, 404, nil)
	save(bob, "guillaume", 5, 204)
	save(bob, "guillaume", 4, 204) // lower: ignored
	save(eve, "guillaume", 7, 204)
	expect(bob, "{5 [{bob Guillaume 5 true}] []}")

	// A public list does not reveal one's games; a friendship does.
	eve.do("PUT", "/api/settings", obj{"name": "eve", "public": true}, 204, nil)
	expect(bob, "{5 [{bob Guillaume 5 true}] []}")
	bob.do("POST", "/api/friends", obj{"username": "eve"}, 204, nil)
	eve.do("POST", "/api/friends", obj{"username": "bob"}, 204, nil)
	expect(bob, "{5 [{eve Guillaume 7 false} {bob Guillaume 5 true}] []}")

	// Relatives appear whoever they guess, without naming a person the caller
	// cannot see, and even before their first game.
	zoe := anon.addUser(admin, "zoe")
	zoe.do("POST", "/api/friends", obj{"username": "eve"}, 204, nil)
	eve.do("POST", "/api/friends", obj{"username": "zoe"}, 204, nil)
	save(eve, "zoe", 9, 204)
	save(eve, "bob", 2, 204)
	expect(bob, "{5 [{eve  9 false} {eve Guillaume 7 false} {bob Guillaume 5 true} {eve bob 2 false}] []}")
	expect(zoe, "{0 [{eve zoe 9 false} {eve Guillaume 7 false} {eve  2 false}] []}")
	eve.do("GET", "/api/records?profile=guillaume", nil, 200, &board)
	if fmt.Sprint(board.Waiting) != "[zoe]" {
		t.Fatalf("waiting = %v", board.Waiting)
	}
}

func TestFamilies(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	eve := anon.addUser(admin, "eve")
	zoe := anon.addUser(admin, "zoe")
	bobID, eveID, zoeID := bob.profileID(), eve.profileID(), zoe.profileID()
	member := func(id int64) string { return fmt.Sprintf("/api/families/1/members/%d", id) }

	admin.do("POST", "/api/families", obj{"name": "X"}, 403, nil) // no profile
	bob.do("POST", "/api/families", obj{"name": "Un"}, 201, nil)
	eve.do("POST", "/api/families/1/members", obj{"username": "eve"}, 404, nil) // not in it
	bob.do("POST", "/api/families/1/members", obj{"username": "eve"}, 204, nil)
	bob.do("POST", "/api/families/1/members", obj{"username": "eve"}, 409, nil)

	// An invitation shows nothing until it is accepted, by the guest alone.
	bob.sees("eve", false)
	eve.sees("bob", false)
	bob.do("PUT", member(eveID), obj{"role": "head"}, 409, nil)
	zoe.do("POST", "/api/families/1/accept", nil, 404, nil)
	eve.do("POST", "/api/families/1/accept", nil, 204, nil)
	bob.sees("eve", true)
	eve.sees("bob", true)

	// A member cannot manage the family.
	eve.do("POST", "/api/families/1/members", obj{"username": "zoe"}, 403, nil)
	eve.do("PUT", "/api/families/1", obj{"name": "Y"}, 403, nil)
	eve.do("PUT", member(eveID), obj{"role": "head"}, 403, nil)
	eve.do("DELETE", member(bobID), nil, 403, nil)
	eve.do("DELETE", "/api/families/1", nil, 403, nil)

	// There is always a head.
	bob.do("PUT", member(bobID), obj{"role": "member"}, 409, nil)
	bob.do("DELETE", member(bobID), nil, 409, nil)
	bob.do("PUT", member(eveID), obj{"role": "head"}, 204, nil)
	bob.do("PUT", member(bobID), obj{"role": "member"}, 204, nil)
	bob.do("DELETE", "/api/families/1", nil, 403, nil)

	// Several families; leaving one ends its access only.
	zoe.do("POST", "/api/families", obj{"name": "Deux"}, 201, nil)
	zoe.do("POST", "/api/families/2/members", obj{"username": "bob"}, 204, nil)
	bob.do("POST", "/api/families/2/accept", nil, 204, nil)
	var list []family
	bob.do("GET", "/api/families", nil, 200, &list)
	if len(list) != 2 || list[0].Name != "Deux" || list[1].Role != "member" || len(list[1].Members) != 2 {
		t.Fatalf("families = %+v", list)
	}
	zoe.sees("eve", false) // sharing bob is not enough
	bob.do("DELETE", member(bobID), nil, 204, nil)
	bob.sees("eve", false)
	bob.sees("zoe", true)

	// With a head around, nobody needs an admin.
	ask := func(c *client, member int64, want int) {
		t.Helper()
		c.do("POST", "/api/families/2/head-request", obj{"member": member}, want, nil)
	}
	ask(bob, bobID, 409)
	// Without one, a member proposes somebody and an admin decides.
	admin.do("DELETE", fmt.Sprintf("/api/users/%d", zoeID), obj{"password": "admin-password"}, 204, nil) // same ids: profile 1 is Guillaume, user 1 the admin
	bob.do("GET", "/api/families", nil, 200, &list)
	if len(list) != 1 || !list[0].Headless || list[0].Role != "member" {
		t.Fatalf("families after deletion = %+v", list)
	}
	ask(eve, eveID, 404)
	ask(bob, eveID, 404)
	ask(bob, bobID, 204)
	ask(bob, bobID, 409)
	bob.do("GET", "/api/head-requests", nil, 403, nil)
	bob.do("POST", "/api/head-requests/1/accept", nil, 403, nil)
	var requests []headRequest
	admin.do("GET", "/api/head-requests", nil, 200, &requests)
	if len(requests) != 1 || requests[0].Family != "Deux" || requests[0].Member != "bob" {
		t.Fatalf("requests = %+v", requests)
	}
	admin.do("POST", "/api/head-requests/1/reject", nil, 204, nil)
	ask(bob, bobID, 204) // one may ask again
	admin.do("POST", "/api/head-requests/2/accept", nil, 204, nil)
	admin.do("POST", "/api/head-requests/2/accept", nil, 404, nil)
	bob.do("GET", "/api/families", nil, 200, &list)
	if list[0].Role != "head" || list[0].Headless {
		t.Fatalf("family after promotion = %+v", list[0])
	}

	// A suspended head is not available either.
	bob.do("POST", "/api/families/2/members", obj{"username": "eve"}, 204, nil)
	eve.do("POST", "/api/families/2/accept", nil, 204, nil)
	admin.do("POST", fmt.Sprintf("/api/users/%d/suspend", bobID), nil, 204, nil)
	ask(eve, eveID, 204)
}

func TestLogs(t *testing.T) {
	anon := newTestApp(t)
	admin := anon.login("admin", "admin-password")
	bob := anon.addUser(admin, "bob")
	anon.do("POST", "/api/login", obj{"username": "my-secret", "password": "x"}, 401, nil)
	for range 6 {
		(&client{t: t, handler: anon.handler, ip: "10.0.0.9"}).login("bob", "bob-password")
	}

	anon.do("GET", "/api/logs", nil, 401, nil)
	bob.do("GET", "/api/logs", nil, 403, nil)
	bob.do("DELETE", "/api/logs?days=0", nil, 403, nil)
	var out struct {
		Events []loggedEvent
		Status struct {
			Database int64 `json:"database_bytes"`
			Accounts int
		}
	}
	admin.do("GET", "/api/logs", nil, 200, &out)
	if out.Status.Accounts != 2 || out.Status.Database == 0 {
		t.Fatalf("status = %+v", out.Status)
	}
	for _, e := range out.Events {
		if strings.Contains(e.Message, "my-secret") || strings.Contains(e.Message, "password") {
			t.Fatalf("leaked: %+v", e)
		}
	}
	admin.do("GET", "/api/logs?category=auth&q=10.0.0.9", nil, 200, &out)
	if len(out.Events) != 6 || out.Events[0].Message != "Connexion de bob" || out.Events[0].ID < out.Events[1].ID {
		t.Fatalf("events = %+v", out.Events)
	}
	admin.do("GET", fmt.Sprintf("/api/logs?category=auth&q=10.0.0.9&before=%d", out.Events[3].ID), nil, 200, &out)
	if len(out.Events) != 2 {
		t.Fatalf("older events = %+v", out.Events)
	}

	admin.do("DELETE", "/api/logs?days=30", obj{"password": "admin-password"}, 204, nil) // all recent: kept
	admin.do("GET", "/api/logs?category=auth", nil, 200, &out)
	if len(out.Events) == 0 {
		t.Fatal("recent events were deleted")
	}
	admin.do("DELETE", "/api/logs?days=0", obj{"password": "admin-password"}, 204, nil)
	admin.do("GET", "/api/logs", nil, 200, &out)
	if len(out.Events) != 1 || !strings.Contains(out.Events[0].Message, "a effacé tout le journal") {
		t.Fatalf("after deletion = %+v", out.Events)
	}
}
