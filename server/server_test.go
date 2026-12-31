package server_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/labstack/echo/v4"
	"wilin.info/api/database/kalan"
	"wilin.info/api/database/proposal"
	"wilin.info/api/database/refreshtoken"
	"wilin.info/api/migrations"
	"wilin.info/api/server"
	"wilin.info/api/server/services"
)

// These tests need a MariaDB, given by TEST_DB_DSN, with a user who may create databases:
//
//	docker run -d --rm --name wilin-test -p 3307:3306 -e MARIADB_ROOT_PASSWORD=test mariadb:11.4
//	TEST_DB_DSN="root:test@(127.0.0.1:3307)/" go test ./...
//
// Each test creates its own database and drops it, so existing ones are never touched.

const (
	guest = 0
	userA = 1
	userB = 2
	admin = 3

	tami = 1 // an approved word
)

// newDatabase returns an empty database that is dropped when the test ends.
func newDatabase(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DB_DSN")
	if dsn == "" {
		t.Skip("TEST_DB_DSN is not set")
	}

	config, err := mysql.ParseDSN(dsn)
	must(t, err)
	config.ParseTime = true
	config.ClientFoundRows = true // like main.go
	config.DBName = ""
	root, err := sql.Open("mysql", config.FormatDSN())
	must(t, err)

	name := "wilin_test_" + rand.Text()
	_, err = root.Exec("CREATE DATABASE " + name)
	must(t, err)

	config.DBName = name
	db, err := sql.Open("mysql", config.FormatDSN())
	must(t, err)

	t.Cleanup(func() {
		_ = db.Close()
		_, _ = root.Exec("DROP DATABASE " + name)
		_ = root.Close()
	})
	return db
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	must(t, db.QueryRow(query).Scan(&n))
	return n
}

// seedOldDatabase fills a database from before proposals moved into kalan.
func seedOldDatabase(t *testing.T, db *sql.DB) {
	t.Helper()
	must(t, migrations.RunTo(db, 1))
	for _, statement := range []string{
		`INSERT INTO users (id, email, username, password, role) VALUES
			(1, 'a@test', 'usera', 'x', 'user'),
			(2, 'b@test', 'userb', 'x', 'user'),
			(3, 'c@test', 'admin', 'x', 'admin')`,
		`INSERT INTO kalan (id, entry, pos, gloss, notes) VALUES
			(1, 'tami', 'N', 'thing', ''),
			(2, 'moto', 'V TR', 'to eat', '')`,
		`INSERT INTO proposals (id, user_id, entry, pos, gloss, notes) VALUES
			(1, 1, 'loikin', 'N', 'secretgloss', 'secretnote'),
			(2, 2, 'miwilan', 'N', 'fruit season', '')`,
	} {
		_, err := db.Exec(statement)
		must(t, err)
	}
}

type api struct {
	*echo.Echo
	t        *testing.T
	db       *sql.DB
	sessions map[int]int32 // the refresh token row of each user who has made a request
}

func newAPI(t *testing.T) api {
	t.Helper()
	t.Setenv("SECRET_KEY", "test")
	db := newDatabase(t)
	seedOldDatabase(t, db)
	must(t, migrations.Run(db))
	e := server.New(db)
	e.Logger.SetOutput(io.Discard)
	return api{e, t, db, map[int]int32{}}
}

// session returns the id of the user's refresh token, and makes one the first time.
func (a api) session(user int) int32 {
	a.t.Helper()
	if id, ok := a.sessions[user]; ok {
		return id
	}
	result, err := refreshtoken.New(a.db).Create(context.Background(), refreshtoken.CreateParams{
		UserID:    int32(user),
		ExpiredAt: time.Now().Add(31 * 24 * time.Hour),
	})
	must(a.t, err)
	id, err := result.LastInsertId()
	must(a.t, err)
	a.sessions[user] = int32(id)
	return int32(id)
}

func (a api) send(user int, method, path, body string) (int, string) {
	a.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	if user != guest {
		token, err := services.GenerateToken(services.AuthToken, strconv.Itoa(user), a.session(user), 5)
		must(a.t, err)
		req.AddCookie(&http.Cookie{Name: services.AuthToken, Value: token})
	}
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (a api) expect(user int, method, path, body string, want int) string {
	a.t.Helper()
	got, response := a.send(user, method, path, body)
	if got != want {
		a.t.Errorf("user %d: %s %s %s\ngot: %d %s, want: %d", user, method, path, body, got, response, want)
	}
	return response
}

func (a api) isApproved(id int) bool {
	a.t.Helper()
	return count(a.t, a.db, fmt.Sprintf("SELECT COUNT(*) FROM kalan WHERE id = %d AND is_approved", id)) == 1
}

// propose adds a proposal through the API and returns its id.
func (a api) propose(user int, entry string) int {
	a.t.Helper()
	response := a.expect(user, http.MethodPost, "/proposal",
		fmt.Sprintf(`{"entry":%q,"pos":"N","gloss":"g","notes":"n"}`, entry), http.StatusCreated)
	var created struct {
		ID         int `json:"id"`
		ProposedBy int `json:"proposedBy"`
	}
	must(a.t, json.Unmarshal([]byte(response), &created))
	if created.ProposedBy != user {
		a.t.Errorf("proposedBy: got %d, want %d", created.ProposedBy, user)
	}
	return created.ID
}

func (a api) proposalEntries(user int, path string) []string {
	a.t.Helper()
	var list struct {
		Proposals []struct {
			Entry    string `json:"entry"`
			Username string `json:"username"`
		} `json:"proposals"`
	}
	must(a.t, json.Unmarshal([]byte(a.expect(user, http.MethodGet, path, "", http.StatusOK)), &list))
	entries := []string{}
	for _, p := range list.Proposals {
		if p.Username == "" {
			a.t.Errorf("%s has no username", p.Entry)
		}
		entries = append(entries, p.Entry)
	}
	return entries
}

func TestMigrationsMoveProposalsOnce(t *testing.T) {
	db := newDatabase(t)
	seedOldDatabase(t, db)

	for range 3 { // the first start and two restarts
		must(t, migrations.Run(db))
		for query, want := range map[string]int{
			"SELECT COUNT(*) FROM kalan WHERE is_approved":     2,
			"SELECT COUNT(*) FROM kalan WHERE NOT is_approved": 2,
			"SELECT COUNT(*) FROM proposals":                   2,
			"SELECT COUNT(*) FROM goose_db_version":            7, // goose's own 0, then 1 to 6
			`SELECT COUNT(*) FROM kalan k JOIN proposals p
				ON p.entry = k.entry AND p.pos = k.pos AND p.gloss = k.gloss
				AND p.notes = k.notes AND p.user_id = k.proposed_by`: 2,
		} {
			if got := count(t, db, query); got != want {
				t.Errorf("%s\ngot: %d, want: %d", query, got, want)
			}
		}
	}
}

func TestMigrationsBuildEmptyDatabase(t *testing.T) {
	db := newDatabase(t)
	must(t, migrations.Run(db))
	if got := count(t, db, "SELECT COUNT(*) FROM kalan"); got != 0 {
		t.Errorf("got: %d words, want: 0", got)
	}
}

func TestPendingWordsAreNeverPublic(t *testing.T) {
	a := newAPI(t)
	id := a.propose(userA, "loikintao")

	for _, user := range []int{guest, userA, userB, admin} {
		for _, path := range []string{
			"/kalan",
			"/kalan/paginated",
			"/kalan/paginated?search=loikin",
			"/kalan/paginated?search=secret",
			"/kalan/paginated?search=secret&fields=gloss",
			"/kalan/paginated?search=secret&fields=notes",
			"/kalan/paginated?search=N&fields=pos&sort=entry",
		} {
			response := a.expect(user, http.MethodGet, path, "", http.StatusOK)
			if strings.Contains(response, "loikin") || strings.Contains(response, "miwilan") {
				t.Errorf("user %d: %s shows a proposal: %s", user, path, response)
			}
		}
		a.expect(user, http.MethodGet, fmt.Sprintf("/kalan/%d", id), "", http.StatusNotFound)

		response := a.expect(user, http.MethodGet, "/kalan/paginated", "", http.StatusOK)
		if !strings.Contains(response, `"kalanCount":2`) {
			t.Errorf("user %d: proposals are counted: %s", user, response)
		}
	}

	// The word endpoints can't change a proposal either, not even for an admin
	body := fmt.Sprintf(`{"id":%d,"entry":"x","pos":"N","gloss":"x","notes":""}`, id)
	a.expect(admin, http.MethodPut, "/kalan", body, http.StatusNotFound)
	a.expect(admin, http.MethodDelete, fmt.Sprintf("/kalan/%d", id), "", http.StatusNotFound)
}

func TestWordFieldsStayTheSame(t *testing.T) {
	a := newAPI(t)
	fields := `"id":1,"entry":"tami","pos":"N","gloss":"thing","notes":""`
	want := "{" + fields + `,"sources":[]}`
	if got := strings.TrimSpace(a.expect(admin, http.MethodGet, "/kalan/1", "", http.StatusOK)); got != want {
		t.Errorf("got: %s, want: %s", got, want)
	}
	for _, path := range []string{"/kalan", "/kalan/paginated"} {
		if got := a.expect(guest, http.MethodGet, path, "", http.StatusOK); !strings.Contains(got, "{"+fields+"}") {
			t.Errorf("%s: got: %s, want it to contain: {%s}", path, got, fields)
		}
	}
}

func TestWhoSeesWhichProposals(t *testing.T) {
	a := newAPI(t)

	a.expect(guest, http.MethodGet, "/proposal", "", http.StatusUnauthorized)
	a.expect(userA, http.MethodGet, "/proposal", "", http.StatusForbidden)
	a.expect(guest, http.MethodGet, "/proposal/me", "", http.StatusUnauthorized)

	for _, test := range []struct {
		user int
		path string
		want []string
	}{
		{admin, "/proposal", []string{"loikin", "miwilan"}},
		{admin, "/proposal/me", []string{}},
		{userA, "/proposal/me", []string{"loikin"}},
		{userB, "/proposal/me", []string{"miwilan"}},
	} {
		if got := a.proposalEntries(test.user, test.path); !slices.Equal(got, test.want) {
			t.Errorf("user %d: %s\ngot: %v, want: %v", test.user, test.path, got, test.want)
		}
	}
}

func TestNoProposalsIsAnEmptyList(t *testing.T) {
	a := newAPI(t)
	_, err := a.db.Exec("DELETE FROM kalan WHERE NOT is_approved")
	must(t, err)
	for _, path := range []string{"/proposal", "/proposal/me"} {
		response := a.expect(admin, http.MethodGet, path, "", http.StatusOK)
		if strings.TrimSpace(response) != `{"proposals":[]}` {
			t.Errorf("%s: got %s", path, response)
		}
	}
}

func TestOnlyOwnerAndAdminTouchAProposal(t *testing.T) {
	a := newAPI(t)

	for _, test := range []struct{ user, view, edit, delete int }{
		{guest, 401, 401, 401},
		{userB, 403, 403, 403},
		{userA, 200, 200, 204},
		{admin, 200, 200, 204},
	} {
		id := a.propose(userA, "talwomi")
		path := fmt.Sprintf("/proposal/%d", id)
		// isApproved must have no effect here
		body := fmt.Sprintf(`{"id":%d,"entry":"talwomi","pos":"N","gloss":"new","notes":"","isApproved":true}`, id)

		a.expect(test.user, http.MethodGet, path, "", test.view)
		a.expect(test.user, http.MethodPut, "/proposal", body, test.edit)
		if a.isApproved(id) {
			t.Errorf("user %d approved a proposal with PUT", test.user)
		}
		if owners := count(t, a.db, fmt.Sprintf("SELECT COUNT(*) FROM kalan WHERE id = %d AND proposed_by = %d", id, userA)); owners != 1 {
			t.Errorf("user %d changed who the proposal belongs to", test.user)
		}
		a.expect(test.user, http.MethodDelete, path, "", test.delete)
	}
}

func TestApprove(t *testing.T) {
	a := newAPI(t)
	id := a.propose(userA, "talwomi")
	proposalPath := fmt.Sprintf("/proposal/%d", id)
	wordPath := fmt.Sprintf("/kalan/%d", id)
	body := `{"isApproved":true,"gloss":"tool"}`

	a.expect(guest, http.MethodPatch, proposalPath, body, http.StatusUnauthorized)
	a.expect(userA, http.MethodPatch, proposalPath, body, http.StatusForbidden)
	a.expect(userB, http.MethodPatch, proposalPath, body, http.StatusForbidden)

	a.expect(admin, http.MethodPatch, proposalPath, `{}`, http.StatusBadRequest)
	a.expect(admin, http.MethodPatch, proposalPath, `{"gloss":"tool"}`, http.StatusBadRequest)
	a.expect(admin, http.MethodPatch, proposalPath, `{"isApproved":true,"entry":""}`, http.StatusBadRequest)
	if a.isApproved(id) {
		t.Fatal("approved by a request that should have failed")
	}

	a.expect(admin, http.MethodPatch, proposalPath, body, http.StatusOK)

	// Same id, the new gloss, and the fields that weren't sent are unchanged
	want := fmt.Sprintf(`{"id":%d,"entry":"talwomi","pos":"N","gloss":"tool","notes":"n","sources":[]}`, id)
	if got := strings.TrimSpace(a.expect(guest, http.MethodGet, wordPath, "", http.StatusOK)); got != want {
		t.Errorf("got: %s, want: %s", got, want)
	}

	// It's a word now, so nobody can reach it as a proposal, least of all the person who proposed it
	edit := fmt.Sprintf(`{"id":%d,"entry":"hacked","pos":"N","gloss":"hacked","notes":""}`, id)
	for _, user := range []int{userA, userB, admin} {
		a.expect(user, http.MethodGet, proposalPath, "", http.StatusNotFound)
		a.expect(user, http.MethodPut, "/proposal", edit, http.StatusNotFound)
		a.expect(user, http.MethodDelete, proposalPath, "", http.StatusNotFound)
	}
	a.expect(admin, http.MethodPatch, proposalPath, body, http.StatusNotFound)
	for user, path := range map[int]string{userA: "/proposal/me", admin: "/proposal"} {
		if slices.Contains(a.proposalEntries(user, path), "talwomi") {
			t.Errorf("user %d still sees the approved word in %s", user, path)
		}
	}
	if got := strings.TrimSpace(a.expect(guest, http.MethodGet, wordPath, "", http.StatusOK)); got != want {
		t.Errorf("changed after approval: %s, want: %s", got, want)
	}
}

func TestWordsNeverBecomeProposals(t *testing.T) {
	a := newAPI(t)
	hacked := `{"id":1,"entry":"tami","pos":"N","gloss":"hacked","notes":"","isApproved":false}`

	for _, test := range []struct {
		user         int
		method, path string
		body         string
		want         int
	}{
		{userA, http.MethodPatch, "/proposal/1", `{"isApproved":false}`, 403},
		{admin, http.MethodPatch, "/proposal/1", `{"isApproved":false}`, 400},
		{admin, http.MethodPatch, "/proposal/1", `{"isApproved":true,"gloss":"hacked"}`, 404},
		{userA, http.MethodPut, "/proposal", hacked, 404},
		{admin, http.MethodPut, "/proposal", hacked, 404},
		{userA, http.MethodPut, "/kalan", hacked, 403},
		{userA, http.MethodDelete, "/proposal/1", "", 404},
		{userA, http.MethodPost, "/proposal", hacked, 201}, // a new proposal, with a new id
	} {
		a.expect(test.user, test.method, test.path, test.body, test.want)
		unchanged := "SELECT COUNT(*) FROM kalan WHERE id = 1 AND is_approved AND gloss = 'thing' AND proposed_by IS NULL"
		if count(t, a.db, unchanged) != 1 {
			t.Fatalf("user %d changed tami with %s %s %s", test.user, test.method, test.path, test.body)
		}
	}

	// An admin may edit a word, but isApproved is ignored
	a.expect(admin, http.MethodPut, "/kalan", hacked, http.StatusOK)
	if !a.isApproved(tami) {
		t.Error("an admin turned a word into a proposal")
	}
}

// The handlers read a proposal before they change it. If it's approved in between, only the
// queries themselves can still refuse, so they are tested without the handlers here.
func TestQueriesRefuseTheWrongKind(t *testing.T) {
	a := newAPI(t)
	id := int32(a.propose(userA, "talwomi"))
	proposals, words := proposal.New(a.db), kalan.New(a.db)
	ctx := context.Background()

	for name, run := range map[string]func() (sql.Result, error){
		"edit a word as a proposal": func() (sql.Result, error) {
			return proposals.Update(ctx, proposal.UpdateParams{Entry: "hacked", ID: tami})
		},
		"approve a word": func() (sql.Result, error) {
			return proposals.Approve(ctx, proposal.ApproveParams{Entry: "hacked", ID: tami})
		},
		"delete a word as a proposal": func() (sql.Result, error) { return proposals.Delete(ctx, tami) },
		"edit a proposal as a word": func() (sql.Result, error) {
			return words.UpdateKalan(ctx, kalan.UpdateKalanParams{Entry: "hacked", ID: id})
		},
		"delete a proposal as a word": func() (sql.Result, error) { return words.DeleteKalan(ctx, id) },
	} {
		result, err := run()
		must(t, err)
		if rows, _ := result.RowsAffected(); rows != 0 {
			t.Errorf("%s: changed %d rows, want: 0", name, rows)
		}
	}
}

// The site's current approval page creates the word, then deletes the proposal.
func TestOldWayOfApprovingStillWorks(t *testing.T) {
	a := newAPI(t)
	id := a.propose(userA, "talwomi")
	a.expect(admin, http.MethodPost, "/kalan", `{"entry":"talwomi","pos":"N","gloss":"g","notes":""}`, http.StatusCreated)
	a.expect(admin, http.MethodDelete, fmt.Sprintf("/proposal/%d", id), "", http.StatusNoContent)

	response := a.expect(guest, http.MethodGet, "/kalan/paginated?search=talwomi", "", http.StatusOK)
	if !strings.Contains(response, `"kalanCount":1`) {
		t.Errorf("got: %s", response)
	}
}
