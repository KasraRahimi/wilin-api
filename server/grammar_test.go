package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wilin.info/api/server/services"
)

type grammarVersion struct {
	ID       int       `json:"id"`
	Content  string    `json:"content"`
	Username string    `json:"username"`
	SavedAt  time.Time `json:"savedAt"`
}

func grammarBody(content string, basedOn int) string {
	body, _ := json.Marshal(map[string]any{"content": content, "basedOn": basedOn})
	return string(body)
}

func (a api) grammar(user int) grammarVersion {
	a.t.Helper()
	var version grammarVersion
	must(a.t, json.Unmarshal([]byte(a.expect(user, http.MethodGet, "/grammar", "", http.StatusOK)), &version))
	return version
}

// saveGrammar saves as the admin and returns the new version.
func (a api) saveGrammar(content string, basedOn int) grammarVersion {
	a.t.Helper()
	response := a.expect(admin, http.MethodPut, "/grammar", grammarBody(content, basedOn), http.StatusOK)
	var version grammarVersion
	must(a.t, json.Unmarshal([]byte(response), &version))
	return version
}

func (a api) grammarVersions() []grammarVersion {
	a.t.Helper()
	response := a.expect(admin, http.MethodGet, "/grammar/versions", "", http.StatusOK)
	var list struct {
		Versions []grammarVersion `json:"versions"`
	}
	must(a.t, json.Unmarshal([]byte(response), &list))
	return list.Versions
}

func TestGrammarIsEmptyAtFirst(t *testing.T) {
	a := newAPI(t)
	want := `{"id":0,"content":"","savedAt":null}`
	for _, user := range []int{guest, userA, admin} {
		got := strings.TrimSpace(a.expect(user, http.MethodGet, "/grammar", "", http.StatusOK))
		if got != want {
			t.Errorf("user %d: got: %s, want: %s", user, got, want)
		}
	}
	got := strings.TrimSpace(a.expect(admin, http.MethodGet, "/grammar/versions", "", http.StatusOK))
	if got != `{"versions":[]}` {
		t.Errorf("versions: got: %s", got)
	}
}

func TestOnlyAdminsWriteGrammar(t *testing.T) {
	a := newAPI(t)
	id := a.saveGrammar("# Wilin", 0).ID

	for user, want := range map[int]int{
		guest: http.StatusUnauthorized,
		userA: http.StatusForbidden,
	} {
		a.expect(user, http.MethodPut, "/grammar", grammarBody("x", id), want)
		a.expect(user, http.MethodGet, "/grammar/versions", "", want)
		a.expect(user, http.MethodGet, fmt.Sprintf("/grammar/versions/%d", id), "", want)
		if got := a.grammar(user).Content; got != "# Wilin" {
			t.Errorf("user %d: got: %q", user, got)
		}
	}
}

func TestSavedGrammarIsThePage(t *testing.T) {
	a := newAPI(t)
	// Letters outside ASCII, HTML and Windows line ends all come back as they were typed
	first := "# Wilin\r\n\r\n> tai’ki t͡ʃ 🙂\n> you-with\n\n<b>&amp;</b>"
	saved := a.saveGrammar(first, 0)
	if saved.Content != first || time.Since(saved.SavedAt).Abs() > time.Minute {
		t.Errorf("the save answered: %+v", saved)
	}
	if got := a.grammar(guest); got != saved {
		t.Errorf("got: %+v, want: %+v", got, saved)
	}

	second := a.saveGrammar("# New", saved.ID)
	if got := a.grammar(guest); got.Content != "# New" || got.ID != second.ID {
		t.Errorf("got: %+v, want: %+v", got, second)
	}

	versions := a.grammarVersions()
	if len(versions) != 2 || versions[0].ID != second.ID || versions[1].ID != saved.ID {
		t.Errorf("versions aren't newest first: %+v", versions)
	}
	for _, version := range versions {
		if version.Username != "admin" || version.Content != "" {
			t.Errorf("got: %+v, want admin and no content", version)
		}
	}

	response := a.expect(admin, http.MethodGet, fmt.Sprintf("/grammar/versions/%d", saved.ID), "", http.StatusOK)
	var old grammarVersion
	must(t, json.Unmarshal([]byte(response), &old))
	if old != saved {
		t.Errorf("old version: got: %+v, want: %+v", old, saved)
	}
	a.expect(admin, http.MethodGet, "/grammar/versions/999", "", http.StatusNotFound)
	a.expect(admin, http.MethodGet, "/grammar/versions/x", "", http.StatusBadRequest)
}

func TestSavingOverANewerVersionIsRefused(t *testing.T) {
	a := newAPI(t)
	first := a.saveGrammar("first", 0)
	second := a.saveGrammar("second", first.ID)

	for _, basedOn := range []int{0, first.ID, second.ID + 1} {
		a.expect(admin, http.MethodPut, "/grammar", grammarBody("late", basedOn), http.StatusConflict)
	}
	if got := a.grammar(guest).Content; got != "second" {
		t.Errorf("got: %q, want: second", got)
	}
	if got := count(t, a.db, "SELECT COUNT(*) FROM grammar_versions"); got != 2 {
		t.Errorf("got: %d versions, want: 2", got)
	}
}

func TestOnlyOneOfTwoSavesAtOnceWins(t *testing.T) {
	a := newAPI(t)
	first := a.saveGrammar("first", 0)
	a.session(admin) // made here, so that the goroutines only read it

	var wait sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wait.Go(func() {
			codes[i], _ = a.send(admin, http.MethodPut, "/grammar", grammarBody(fmt.Sprint(i), first.ID))
		})
	}
	wait.Wait()

	saved := 0
	for _, code := range codes {
		switch code {
		case http.StatusOK:
			saved++
		case http.StatusConflict:
		default:
			t.Errorf("got: %d, want: 200 or 409", code)
		}
	}
	if saved != 1 {
		t.Errorf("got: %d saves, want: 1", saved)
	}
}

func TestBadGrammarIsRefused(t *testing.T) {
	a := newAPI(t)
	for name, body := range map[string]string{
		"empty":    grammarBody("", 0),
		"spaces":   grammarBody(" \n\t ", 0),
		"too long": grammarBody(strings.Repeat("a", 500_001), 0),
		"not JSON": "{",
	} {
		if code, _ := a.send(admin, http.MethodPut, "/grammar", body); code != http.StatusBadRequest {
			t.Errorf("%s: got: %d, want: 400", name, code)
		}
	}
	if got := count(t, a.db, "SELECT COUNT(*) FROM grammar_versions"); got != 0 {
		t.Errorf("got: %d versions, want: 0", got)
	}
}

func TestLongGrammarIsSaved(t *testing.T) {
	a := newAPI(t)
	id := 0
	for _, bytes := range []int{100_000, 500_000} { // the whole PDF has 96 KB of text
		content := strings.Repeat("’", bytes/3)
		id = a.saveGrammar(content, id).ID
		if a.grammar(guest).Content != content {
			t.Errorf("%d bytes came back changed", bytes)
		}
	}
}

func TestOldGrammarVersionsAreDeleted(t *testing.T) {
	a := newAPI(t)
	ids := []int{0}
	for i := range 101 {
		ids = append(ids, a.saveGrammar(fmt.Sprint(i), ids[len(ids)-1]).ID)
		if i == 50 { // ids can have gaps
			_, err := a.db.Exec("ALTER TABLE grammar_versions AUTO_INCREMENT = 1000")
			must(t, err)
		}
	}

	versions := a.grammarVersions()
	if len(versions) != 100 {
		t.Fatalf("got: %d versions, want: 100", len(versions))
	}
	if newest, oldest := versions[0].ID, versions[99].ID; newest != ids[101] || oldest != ids[2] {
		t.Errorf("kept %d to %d, want: %d to %d", oldest, newest, ids[2], ids[101])
	}
}

func TestDeletingAnAccountKeepsItsGrammar(t *testing.T) {
	a := newAPI(t)
	a.saveGrammar("# Wilin", 0)
	_, err := a.db.Exec(fmt.Sprintf("UPDATE users SET role = '%s' WHERE id = %d", services.ROLE_ADMIN, userA))
	must(t, err)
	_, err = a.db.Exec(fmt.Sprintf("DELETE FROM users WHERE id = %d", admin))
	must(t, err)

	if got := a.grammar(guest).Content; got != "# Wilin" {
		t.Errorf("got: %q", got)
	}
	response := a.expect(userA, http.MethodGet, "/grammar/versions", "", http.StatusOK)
	if !strings.Contains(response, `"username":""`) {
		t.Errorf("got: %s, want an empty username", response)
	}
}
