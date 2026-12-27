package router

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/labstack/echo/v4"
	"wilin.info/api/database/derivation"
)

const (
	MAX_SOURCES      = 20
	MAX_AFFIX_LENGTH = 31 // the size of the column
)

var (
	ErrUnknownSource     = errors.New("unknown source")
	ErrSourceNotApproved = errors.New("source not approved")
	ErrCircularSource    = errors.New("circular source")
)

// SourceDTO is one part of a word. talwinilmo has one: talwin, with the affix "-ilmo".
// Only the id and the affix are read from a request. The list order is the position.
type SourceDTO struct {
	ID    int     `json:"id"`
	Entry string  `json:"entry"`
	Gloss string  `json:"gloss"`
	Affix *string `json:"affix"`
}

// RelatedDTO is a word above or below another one, Depth steps away.
type RelatedDTO struct {
	ID      int         `json:"id"`
	Entry   string      `json:"entry"`
	Pos     string      `json:"pos"`
	Gloss   string      `json:"gloss"`
	Depth   int         `json:"depth"`
	Sources []SourceDTO `json:"sources"`
}

type RelatedWordsDTO struct {
	Ancestors   []RelatedDTO `json:"ancestors"`
	Descendants []RelatedDTO `json:"descendants"`
}

type link struct {
	WordID   int32
	SourceID int32
}

type step struct {
	id    int32
	depth int
}

// neighbours gives, for each word, the words one step above it and one step below it.
func neighbours(links []link) (up, down map[int32][]int32) {
	up, down = map[int32][]int32{}, map[int32][]int32{}
	for _, l := range links {
		up[l.WordID] = append(up[l.WordID], l.SourceID)
		down[l.SourceID] = append(down[l.SourceID], l.WordID)
	}
	return up, down
}

// walk finds all the ancestors or all the descendants of a word. Pass it the up map from
// neighbours to get ancestors, or the down map to get descendants.
//
// Example: words 2 and 3 are built from word 1, and word 4 is built from word 2.
// Then down is {1: [2, 3], 2: [4]}, and walk(1, down) returns 2 and 3 with depth 1,
// then 4 with depth 2.
func walk(start int32, next map[int32][]int32) []step {
	seen := map[int32]bool{start: true} // so that no word is added twice
	steps := []step{{start, 0}}
	// steps grows during the loop, so the words we find get their own neighbours checked too
	for i := 0; i < len(steps); i++ {
		for _, id := range next[steps[i].id] {
			if !seen[id] {
				seen[id] = true
				steps = append(steps, step{id, steps[i].depth + 1})
			}
		}
	}
	return steps[1:] // leave out start itself
}

// A sourceRule says whether a word may be used as a source.
type sourceRule func(source derivation.ReadWordsRow) error

// onlyApproved is the rule for words: they are public, so all their parts must be too.
func onlyApproved(source derivation.ReadWordsRow) error {
	if !source.IsApproved {
		return ErrSourceNotApproved
	}
	return nil
}

// approvedOrBy is the rule for proposals: they can also be built on other proposals by the
// same person. Anyone else's gets the same answer as an id that doesn't exist.
func approvedOrBy(userID int32) sourceRule {
	return func(source derivation.ReadWordsRow) error {
		if source.IsApproved || (source.ProposedBy.Valid && source.ProposedBy.Int32 == userID) {
			return nil
		}
		return ErrUnknownSource
	}
}

// replaceSources makes sent the list of parts of a word, then fills in their entry and gloss.
// If the request had no list (nil), the current parts stay as they are.
func (r *Router) replaceSources(tx *sql.Tx, wordID int32, sent *[]SourceDTO, rule sourceRule) error {
	if sent == nil {
		return nil
	}
	sources := *sent
	if len(sources) > MAX_SOURCES {
		return ErrInvalidFormat
	}
	queries := r.derivationQueries.WithTx(tx)

	if len(sources) > 0 {
		if err := r.checkSources(queries, wordID, sources, rule); err != nil {
			return err
		}
	}

	// The old rows still hold their positions, so they have to go before the new ones
	if err := queries.DeleteLinks(r.ctx, wordID); err != nil {
		return err
	}
	for i, source := range sources {
		affix := sql.NullString{}
		if source.Affix != nil {
			affix.String = strings.TrimSpace(*source.Affix)
			affix.Valid = affix.String != ""
		}
		if utf8.RuneCountInString(affix.String) > MAX_AFFIX_LENGTH {
			return ErrInvalidFormat
		}
		err := queries.CreateLink(r.ctx, derivation.CreateLinkParams{
			WordID:   wordID,
			SourceID: int32(source.ID),
			Position: int8(i + 1),
			Affix:    affix,
		})
		if err != nil {
			return err
		}
	}

	saved, err := r.readSources(queries, []int32{wordID})
	if err != nil {
		return err
	}
	*sent = sourcesOf(saved, wordID)
	return nil
}

func (r *Router) checkSources(queries *derivation.Queries, wordID int32, sources []SourceDTO, rule sourceRule) error {
	ids := make([]int32, len(sources))
	for i, source := range sources {
		ids[i] = int32(source.ID)
	}
	words, err := queries.ReadWords(r.ctx, ids)
	if err != nil {
		return err
	}
	found := map[int]derivation.ReadWordsRow{}
	for _, word := range words {
		found[int(word.ID)] = word
	}

	links, err := queries.ReadAllLinks(r.ctx)
	if err != nil {
		return err
	}
	_, down := neighbours(toLinks(links))
	builtOnThis := map[int]bool{int(wordID): true}
	for _, s := range walk(wordID, down) {
		builtOnThis[int(s.id)] = true
	}

	for _, source := range sources {
		word, ok := found[source.ID]
		if !ok {
			return ErrUnknownSource
		}
		if err := rule(word); err != nil {
			return err
		}
		if builtOnThis[source.ID] {
			return ErrCircularSource
		}
	}
	return nil
}

func toLinks[Row derivation.ReadAllLinksRow | derivation.ReadApprovedLinksRow](rows []Row) []link {
	links := make([]link, len(rows))
	for i, row := range rows {
		links[i] = link(row)
	}
	return links
}

// readSources returns the parts of each of these words, in order.
func (r *Router) readSources(queries *derivation.Queries, wordIDs []int32) (map[int32][]SourceDTO, error) {
	rows, err := queries.ReadSources(r.ctx, wordIDs)
	if err != nil {
		return nil, err
	}
	sources := map[int32][]SourceDTO{}
	for _, row := range rows {
		source := SourceDTO{ID: int(row.SourceID), Entry: row.Entry, Gloss: row.Gloss}
		if row.Affix.Valid {
			source.Affix = &row.Affix.String
		}
		sources[row.WordID] = append(sources[row.WordID], source)
	}
	return sources, nil
}

// sourcesOf returns an empty slice, not a nil one, so that the JSON is [] and not null.
func sourcesOf(sources map[int32][]SourceDTO, wordID int32) []SourceDTO {
	if found := sources[wordID]; found != nil {
		return found
	}
	return []SourceDTO{}
}

// saveFailed answers a request whose transaction failed. message is for unexpected errors.
func saveFailed(ctx echo.Context, err error, message string) error {
	for _, known := range []struct {
		err    error
		status int
	}{
		{ErrSourceNotApproved, http.StatusConflict},
		{ErrUnknownSource, http.StatusBadRequest},
		{ErrCircularSource, http.StatusBadRequest},
		{ErrInvalidFormat, http.StatusBadRequest},
	} {
		if errors.Is(err, known.err) {
			return ctx.JSON(known.status, NewErrorJson(known.err.Error()))
		}
	}
	ctx.Logger().Errorf("%s: %v", message, err)
	return ctx.JSON(http.StatusInternalServerError, NewErrorJson(message))
}

func (r *Router) readRelated(wordID int32, links []link) (RelatedWordsDTO, error) {
	up, down := neighbours(links)
	ancestors, descendants := walk(wordID, up), walk(wordID, down)

	ids := []int32{}
	for _, s := range slices.Concat(ancestors, descendants) {
		ids = append(ids, s.id)
	}
	words := map[int32]derivation.ReadWordsRow{}
	sources := map[int32][]SourceDTO{}
	if len(ids) > 0 {
		rows, err := r.derivationQueries.ReadWords(r.ctx, ids)
		if err != nil {
			return RelatedWordsDTO{}, err
		}
		for _, row := range rows {
			words[row.ID] = row
		}
		if sources, err = r.readSources(r.derivationQueries, ids); err != nil {
			return RelatedWordsDTO{}, err
		}
	}

	toDTOs := func(steps []step) []RelatedDTO {
		related := []RelatedDTO{}
		for _, s := range steps {
			word, ok := words[s.id]
			if !ok {
				continue // deleted since the links were read
			}
			related = append(related, RelatedDTO{
				ID:      int(word.ID),
				Entry:   word.Entry,
				Pos:     word.Pos,
				Gloss:   word.Gloss,
				Depth:   s.depth,
				Sources: sourcesOf(sources, s.id),
			})
		}
		return related
	}
	return RelatedWordsDTO{Ancestors: toDTOs(ancestors), Descendants: toDTOs(descendants)}, nil
}

// GetRelatedKalan is public, so it only follows links between approved words.
func (r *Router) GetRelatedKalan(ctx echo.Context) error {
	var param KalanIDParam
	if err := ctx.Bind(&param); err != nil {
		return ctx.JSON(http.StatusBadRequest, NewErrorJson("invalid id"))
	}

	word, err := r.kalanQueries.ReadKalanById(r.ctx, int32(param.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return ctx.JSON(http.StatusNotFound, NewErrorJson("invalid word, does not exist"))
	}
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson("could not fetch word"))
	}

	links, err := r.derivationQueries.ReadApprovedLinks(r.ctx)
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson("could not fetch related words"))
	}
	related, err := r.readRelated(word.ID, toLinks(links))
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson("could not fetch related words"))
	}
	return ctx.JSON(http.StatusOK, related)
}

// GetRelatedProposal can follow every link: a proposal is only ever connected to approved
// words and to proposals by the same person.
func (r *Router) GetRelatedProposal(ctx echo.Context) error {
	params := ProposalIDDTO{}
	if err := ctx.Bind(&params); err != nil {
		return ctx.JSON(http.StatusBadRequest, NewErrorJson(ServerError))
	}
	proposal, answer := r.readViewableProposal(ctx, params.ID)
	if proposal == nil {
		return answer
	}

	links, err := r.derivationQueries.ReadAllLinks(r.ctx)
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson(ServerError))
	}
	related, err := r.readRelated(proposal.ID, toLinks(links))
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson(ServerError))
	}
	return ctx.JSON(http.StatusOK, related)
}
