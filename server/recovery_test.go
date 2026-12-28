package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

const newPassword = `{"password":"kainnanta"}`

type activeRecovery struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	Email     string    `json:"email"`
	ExpiredAt time.Time `json:"expiredAt"`
}

func (a api) requestRecovery(email string) {
	a.t.Helper()
	a.expect(guest, http.MethodPost, "/recovery", fmt.Sprintf(`{"email":%q}`, email), http.StatusNoContent)
}

func (a api) activeRecoveries() []activeRecovery {
	a.t.Helper()
	var list struct {
		Recoveries []activeRecovery `json:"recoveries"`
	}
	must(a.t, json.Unmarshal([]byte(a.expect(admin, http.MethodGet, "/recovery", "", http.StatusOK)), &list))
	return list.Recoveries
}

func (a api) expectLogin(username, password string, want int) {
	a.t.Helper()
	a.expect(guest, http.MethodPost, "/login", fmt.Sprintf(`{"username":%q,"password":%q}`, username, password), want)
}

func TestOnlyAdminsSeeRecoveries(t *testing.T) {
	a := newAPI(t)
	if got := strings.TrimSpace(a.expect(admin, http.MethodGet, "/recovery", "", http.StatusOK)); got != `{"recoveries":[]}` {
		t.Errorf("no recoveries: got %s", got)
	}

	before := time.Now()
	a.requestRecovery("a@test")
	for user, want := range map[int]int{guest: http.StatusUnauthorized, userA: http.StatusForbidden} {
		if response := a.expect(user, http.MethodGet, "/recovery", "", want); response != "" {
			t.Errorf("user %d got %s", user, response)
		}
	}

	list := a.activeRecoveries()
	if len(list) != 1 {
		t.Fatalf("got %d recoveries, want 1", len(list))
	}
	if list[0].Username != "usera" || list[0].Email != "a@test" || len(list[0].ID) != 64 {
		t.Errorf("got %+v", list[0])
	}
	if left := list[0].ExpiredAt.Sub(before); left < 14*time.Minute || left > 16*time.Minute {
		t.Errorf("expires in %v, want 15 minutes", left)
	}
}

func TestUnknownEmailMakesNoRecovery(t *testing.T) {
	a := newAPI(t)
	a.expect(guest, http.MethodPost, "/recovery", `{"email":"nobody@test"}`, http.StatusNotFound)
	a.expect(guest, http.MethodPost, "/recovery", `{"email":"nobody"}`, http.StatusBadRequest)
	if got := len(a.activeRecoveries()); got != 0 {
		t.Errorf("got %d recoveries, want 0", got)
	}
}

// Every link works until one of them is used.
func TestAskingTwiceGivesTwoLinks(t *testing.T) {
	for used := range 2 {
		a := newAPI(t)
		a.requestRecovery("a@test")
		a.requestRecovery("a@test")
		a.requestRecovery("b@test")

		ids := map[string][]string{}
		for _, recovery := range a.activeRecoveries() {
			ids[recovery.Username] = append(ids[recovery.Username], recovery.ID)
		}
		if len(ids["usera"]) != 2 || len(ids["userb"]) != 1 {
			t.Fatalf("got %v", ids)
		}

		// A refused password doesn't use the link up
		a.expect(guest, http.MethodPost, "/recovery/"+ids["usera"][used], `{"password":"short"}`, http.StatusBadRequest)
		a.expect(guest, http.MethodPost, "/recovery/"+ids["usera"][used], newPassword, http.StatusNoContent)
		a.expectLogin("usera", "kainnanta", http.StatusOK)
		a.expectLogin("userb", "kainnanta", http.StatusUnauthorized)

		for _, id := range ids["usera"] {
			a.expect(guest, http.MethodPost, "/recovery/"+id, `{"password":"somethingelse"}`, http.StatusNotFound)
		}
		a.expectLogin("usera", "kainnanta", http.StatusOK)

		// Someone else's link still works
		a.expect(guest, http.MethodPost, "/recovery/"+ids["userb"][0], newPassword, http.StatusNoContent)
	}
}

func TestExpiredLinksAreDead(t *testing.T) {
	a := newAPI(t)
	for _, id := range []string{"expired1", "expired2"} {
		_, err := a.db.Exec("INSERT INTO recoveries (id, user_id, expired_at) VALUES (?, ?, ?)",
			id, userA, time.Now().Add(-time.Minute))
		must(t, err)
	}

	if got := len(a.activeRecoveries()); got != 0 {
		t.Errorf("got %d recoveries, want 0", got)
	}
	a.expect(guest, http.MethodPost, "/recovery/expired1", newPassword, http.StatusNotFound)
	a.expectLogin("usera", "kainnanta", http.StatusUnauthorized)

	// The next request clears out the rest
	a.requestRecovery("b@test")
	if got := count(t, a.db, "SELECT COUNT(*) FROM recoveries"); got != 1 {
		t.Errorf("got %d rows, want 1", got)
	}
}
