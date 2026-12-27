package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// The ids are the ones in the real dictionary
const (
	kain       = 32
	kao        = 63
	talwo      = 117
	nanta      = 136
	kainNanta  = 202
	talwin     = 253
	talwinilmo = 254
	tao        = 340
	talwatan   = 497
	nobody     = 9999
)

func newAPIWithLinks(t *testing.T) api {
	t.Helper()
	a := newAPI(t)
	for _, statement := range []string{
		`INSERT INTO kalan (id, entry, pos, gloss, notes) VALUES
			(32, 'kain', 'N', 'work', ''),
			(63, 'kao', 'V NTR', 'to work', ''),
			(117, 'talwo', 'V TR', 'to use', ''),
			(136, 'nanta', 'N', 'furniture', ''),
			(202, 'kain nanta', 'N', 'desk', ''),
			(253, 'talwin', 'N', 'use', ''),
			(254, 'talwinilmo', 'V NTR', 'useful', ''),
			(340, 'tao', 'V NTR', 'to be lacking', ''),
			(497, 'talwatan', 'N', 'user', '')`,
		`INSERT INTO derivations (word_id, source_id, position, affix) VALUES
			(32, 63, 1, '-in'),
			(202, 32, 1, NULL), (202, 136, 2, NULL),
			(253, 117, 1, '-in'),
			(254, 253, 1, '-ilmo'),
			(497, 117, 1, '-atan')`,
	} {
		_, err := a.db.Exec(statement)
		must(t, err)
	}
	return a
}

// word is the body of a request. sources is raw JSON, or "" to not send the field.
func word(id int, entry, sources string) string {
	if sources != "" {
		sources = `,"sources":` + sources
	}
	return fmt.Sprintf(`{"id":%d,"entry":%q,"pos":"N","gloss":"g","notes":""%s}`, id, entry, sources)
}

// source is one part, without an affix
func source(id int) string { return fmt.Sprintf(`[{"id":%d}]`, id) }

// create posts a word or a proposal and returns its id.
func (a api) create(user int, path, entry, sources string) int {
	a.t.Helper()
	var created struct {
		ID int `json:"id"`
	}
	response := a.expect(user, http.MethodPost, path, word(0, entry, sources), http.StatusCreated)
	must(a.t, json.Unmarshal([]byte(response), &created))
	return created.ID
}

// links lists the rows of a word as "position:source:affix".
func (a api) links(wordID int) []string {
	a.t.Helper()
	rows, err := a.db.Query(`SELECT CONCAT(position, ':', source_id, ':', COALESCE(affix, 'NULL'))
		FROM derivations WHERE word_id = ? ORDER BY position`, wordID)
	must(a.t, err)
	defer rows.Close()
	links := []string{}
	for rows.Next() {
		var l string
		must(a.t, rows.Scan(&l))
		links = append(links, l)
	}
	must(a.t, rows.Err())
	return links
}

func (a api) expectLinks(wordID int, want ...string) {
	a.t.Helper()
	if got := a.links(wordID); !slices.Equal(got, want) {
		a.t.Errorf("links of %d\ngot: %v, want: %v", wordID, got, want)
	}
}

// related lists the ancestors and the descendants as "entry depth".
func (a api) related(user int, path string) (up, down []string) {
	a.t.Helper()
	type words []struct {
		Entry string `json:"entry"`
		Depth int    `json:"depth"`
	}
	var response struct {
		Ancestors   words `json:"ancestors"`
		Descendants words `json:"descendants"`
	}
	must(a.t, json.Unmarshal([]byte(a.expect(user, http.MethodGet, path+"/related", "", http.StatusOK)), &response))
	list := func(ws words) []string {
		entries := []string{}
		for _, w := range ws {
			entries = append(entries, fmt.Sprintf("%s %d", w.Entry, w.Depth))
		}
		return entries
	}
	return list(response.Ancestors), list(response.Descendants)
}

func (a api) expectRelated(user int, path string, wantUp, wantDown []string) {
	a.t.Helper()
	up, down := a.related(user, path)
	if !slices.Equal(up, wantUp) || !slices.Equal(down, wantDown) {
		a.t.Errorf("%s\ngot: %q above and %q below\nwant: %q above and %q below", path, up, down, wantUp, wantDown)
	}
}

func TestRelatedGoesUpAndDownButNotSideways(t *testing.T) {
	a := newAPIWithLinks(t)
	for id, want := range map[int][2][]string{
		talwo:      {{}, {"talwin 1", "talwatan 1", "talwinilmo 2"}},
		talwin:     {{"talwo 1"}, {"talwinilmo 1"}}, // not talwatan
		talwinilmo: {{"talwin 1", "talwo 2"}, {}},
		kao:        {{}, {"kain 1", "kain nanta 2"}},
		kain:       {{"kao 1"}, {"kain nanta 1"}},
		kainNanta:  {{"kain 1", "nanta 1", "kao 2"}, {}},
		tami:       {{}, {}},
	} {
		a.expectRelated(guest, fmt.Sprintf("/kalan/%d", id), want[0], want[1])
	}

	// The whole answer once, affixes included
	want := `{"ancestors":[{"id":117,"entry":"talwo","pos":"V TR","gloss":"to use","depth":1,"sources":[]}],` +
		`"descendants":[{"id":254,"entry":"talwinilmo","pos":"V NTR","gloss":"useful","depth":1,` +
		`"sources":[{"id":253,"entry":"talwin","gloss":"use","affix":"-ilmo"}]}]}`
	if got := strings.TrimSpace(a.expect(guest, http.MethodGet, "/kalan/253/related", "", http.StatusOK)); got != want {
		t.Errorf("got: %s\nwant: %s", got, want)
	}

	a.expect(guest, http.MethodGet, "/kalan/9999/related", "", http.StatusNotFound)
	a.expect(guest, http.MethodGet, "/kalan/abc/related", "", http.StatusBadRequest)
}

func TestSourcesAreSaved(t *testing.T) {
	a := newAPIWithLinks(t)

	for _, test := range []struct {
		user int
		path string
	}{{admin, "/kalan"}, {userA, "/proposal"}} {
		// tao is older than kain nowhere but in the list order
		id := a.create(test.user, test.path, "kaintao", `[{"id":32,"affix":null},{"id":340,"affix":"  "}]`)
		a.expectLinks(id, "1:32:NULL", "2:340:NULL")

		response := a.expect(test.user, http.MethodGet, fmt.Sprintf("%s/%d", test.path, id), "", http.StatusOK)
		want := `"sources":[{"id":32,"entry":"kain","gloss":"work","affix":null},` +
			`{"id":340,"entry":"tao","gloss":"to be lacking","affix":null}]`
		if !strings.Contains(response, want) {
			t.Errorf("got: %s, want it to contain: %s", response, want)
		}

		// Not sent and null: left as they are
		a.expect(test.user, http.MethodPut, test.path, word(id, "kaintao", ""), http.StatusOK)
		a.expect(test.user, http.MethodPut, test.path, word(id, "kaintao", "null"), http.StatusOK)
		a.expectLinks(id, "1:32:NULL", "2:340:NULL")

		// tao moves to position 1, which kain had
		a.expect(test.user, http.MethodPut, test.path, word(id, "kaintao", source(tao)), http.StatusOK)
		a.expectLinks(id, "1:340:NULL")

		// The same part twice, and an affix with spaces around it
		a.expect(test.user, http.MethodPut, test.path,
			word(id, "x", `[{"id":63,"affix":" -in "},{"id":63}]`), http.StatusOK)
		a.expectLinks(id, "1:63:-in", "2:63:NULL")

		a.expect(test.user, http.MethodPut, test.path, word(id, "x", "[]"), http.StatusOK)
		a.expectLinks(id)

		// No sources at all, like the site that is online today
		a.expectLinks(a.create(test.user, test.path, "kaintao", ""))
	}
}

func TestAFailedSaveLeavesNothingBehind(t *testing.T) {
	a := newAPIWithLinks(t)
	pending := a.create(userA, "/proposal", "loikomo", source(tao))
	mine := a.create(userB, "/proposal", "monmo", source(tao))
	words := count(t, a.db, "SELECT COUNT(*) FROM kalan")

	manySources := "[" + strings.TrimSuffix(strings.Repeat(`{"id":340},`, 21), ",") + "]"
	longAffix := fmt.Sprintf(`[{"id":340,"affix":%q}]`, strings.Repeat("a", 32))
	for _, test := range []struct {
		sources             string
		asWord, asProposal  int
		wordErr, proposeErr string
	}{
		{source(nobody), 400, 400, "unknown source", "unknown source"},
		{source(0), 400, 400, "unknown source", "unknown source"},
		{source(tao + 1<<32), 400, 400, "unknown source", "unknown source"},
		// Someone else's proposal looks the same as one that doesn't exist
		{source(pending), 409, 400, "source not approved", "unknown source"},
		{fmt.Sprintf(`[{"id":340},{"id":%d}]`, nobody), 400, 400, "unknown source", "unknown source"},
		{manySources, 400, 400, "invalid format", "invalid format"},
		{longAffix, 400, 400, "invalid format", "invalid format"},
	} {
		for _, request := range []struct {
			user, id    int
			path, error string
			want        int
		}{
			{admin, talwin, "/kalan", test.wordErr, test.asWord},
			{userB, mine, "/proposal", test.proposeErr, test.asProposal},
		} {
			for method, id := range map[string]int{http.MethodPost: 0, http.MethodPut: request.id} {
				response := a.expect(request.user, method, request.path, word(id, "broken", test.sources), request.want)
				if !strings.Contains(response, request.error) {
					t.Errorf("%s %s\ngot: %s, want: %s", request.path, test.sources, response, request.error)
				}
			}
		}
		if got := count(t, a.db, "SELECT COUNT(*) FROM kalan"); got != words {
			t.Fatalf("%s: %d words, want: %d", test.sources, got, words)
		}
		if count(t, a.db, "SELECT COUNT(*) FROM kalan WHERE entry = 'broken'") != 0 {
			t.Fatalf("%s: a word was changed", test.sources)
		}
		a.expectLinks(talwin, "1:117:-in")
		a.expectLinks(mine, "1:340:NULL")
	}
}

func TestAWordCantComeFromItself(t *testing.T) {
	a := newAPIWithLinks(t)
	for _, id := range []int{talwo, talwin, talwinilmo} {
		response := a.expect(admin, http.MethodPut, "/kalan", word(talwo, "talwo", source(id)), http.StatusBadRequest)
		if !strings.Contains(response, "circular source") {
			t.Errorf("talwo from %d: %s", id, response)
		}
	}
	a.expectLinks(talwo)

	// A sibling is fine
	a.expect(admin, http.MethodPut, "/kalan", word(talwatan, "talwatan", source(talwin)), http.StatusOK)
	a.expectLinks(talwatan, "1:253:NULL")
}

func TestApprovalNeedsApprovedSources(t *testing.T) {
	a := newAPIWithLinks(t)
	first := a.create(userA, "/proposal", "miwilin", source(kao))
	second := a.create(userA, "/proposal", "miwilintao", fmt.Sprintf(`[{"id":%d},{"id":340}]`, first))
	path := func(id int) string { return fmt.Sprintf("/proposal/%d", id) }

	for _, sources := range []string{"", fmt.Sprintf(`,"sources":[{"id":%d}]`, first)} {
		response := a.expect(admin, http.MethodPatch, path(second), `{"isApproved":true`+sources+`}`, http.StatusConflict)
		if !strings.Contains(response, "source not approved") {
			t.Errorf("got: %s", response)
		}
		if a.isApproved(second) {
			t.Fatal("approved with a pending source")
		}
		a.expectLinks(second, fmt.Sprintf("1:%d:NULL", first), "2:340:NULL")
	}

	a.expect(admin, http.MethodPatch, path(first), `{"isApproved":true}`, http.StatusOK)
	a.expectLinks(first, "1:63:NULL")
	a.expect(admin, http.MethodPatch, path(second), `{"isApproved":true}`, http.StatusOK)
	a.expectRelated(guest, fmt.Sprintf("/kalan/%d", second), []string{"miwilin 1", "tao 1", "kao 2"}, []string{})

	// Or the admin takes the pending source out while approving
	third := a.create(userA, "/proposal", "third", "")
	fourth := a.create(userA, "/proposal", "fourth", source(third))
	a.expect(admin, http.MethodPatch, path(fourth), `{"isApproved":true,"sources":[{"id":340,"affix":"-in"}]}`, http.StatusOK)
	a.expectLinks(fourth, "1:340:-in")
}

func TestPendingRelativesAreNeverPublic(t *testing.T) {
	a := newAPIWithLinks(t)
	first := a.create(userA, "/proposal", "secretin", source(kao))
	second := a.create(userA, "/proposal", "secretintao", source(first))

	for _, user := range []int{guest, userA, userB, admin} {
		a.expectRelated(user, "/kalan/63", []string{}, []string{"kain 1", "kain nanta 2"})
		a.expect(user, http.MethodGet, fmt.Sprintf("/kalan/%d/related", first), "", http.StatusNotFound)
	}

	path := fmt.Sprintf("/proposal/%d", first)
	a.expect(guest, http.MethodGet, path+"/related", "", http.StatusUnauthorized)
	a.expect(userB, http.MethodGet, path+"/related", "", http.StatusForbidden)
	a.expect(admin, http.MethodGet, "/proposal/63/related", "", http.StatusNotFound)
	for _, user := range []int{userA, admin} {
		a.expectRelated(user, path, []string{"kao 1"}, []string{"secretintao 1"})
	}

	// An admin can edit a proposal that is built on another one by the same person...
	a.expect(admin, http.MethodPut, "/proposal", word(second, "secretintao", source(first)), http.StatusOK)
	// ...but not build it on somebody else's
	other := a.create(userB, "/proposal", "other", "")
	a.expect(admin, http.MethodPut, "/proposal", word(second, "secretintao", source(other)), http.StatusBadRequest)
}

func TestDeletingAWordOnlyUnlinksIt(t *testing.T) {
	a := newAPIWithLinks(t)
	a.expect(admin, http.MethodDelete, "/kalan/32", "", http.StatusNoContent)
	a.expectLinks(kainNanta, "2:136:NULL")
	a.expectRelated(guest, "/kalan/202", []string{"nanta 1"}, []string{})
	a.expectRelated(guest, "/kalan/63", []string{}, []string{})

	// Saving it again closes the gap
	a.expect(admin, http.MethodPut, "/kalan", word(kainNanta, "kain nanta", source(nanta)), http.StatusOK)
	a.expectLinks(kainNanta, "1:136:NULL")
}
