package router

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"wilin.info/api/database/grammar"
)

const (
	MAX_GRAMMAR_BYTES      = 500_000
	GRAMMAR_VERSIONS_LIMIT = 100
)

const (
	GrammarEmpty     = "the grammar page can't be empty"
	GrammarTooLong   = "the grammar page is too long"
	GrammarOutOfDate = "a newer version of the grammar page was saved"
	GrammarNotFound  = "this version doesn't exist"
)

// GrammarDTO is one version of the grammar page. ID is 0 when nothing has been saved yet.
type GrammarDTO struct {
	ID      int        `json:"id"`
	Content string     `json:"content"`
	SavedAt *time.Time `json:"savedAt"`
}

type SaveGrammarDTO struct {
	Content string `json:"content"`
	BasedOn int    `json:"basedOn"` // the version the text was edited from
}

type GrammarVersionDTO struct {
	ID       int       `json:"id"`
	Username string    `json:"username"` // empty if the account was deleted
	SavedAt  time.Time `json:"savedAt"`
}

type GrammarVersionArrayDTO struct {
	Versions []GrammarVersionDTO `json:"versions"`
}

var errGrammarOutOfDate = errors.New(GrammarOutOfDate)

func newGrammarDTO(version grammar.GrammarVersion) GrammarDTO {
	return GrammarDTO{
		ID:      int(version.ID),
		Content: version.Content,
		SavedAt: &version.SavedAt,
	}
}

func (r *Router) GetGrammar(ctx echo.Context) error {
	version, err := r.grammarQueries.ReadNewest(r.ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return ctx.JSON(http.StatusOK, GrammarDTO{})
	}
	if err != nil {
		ctx.Logger().Errorf("could not read the grammar page: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	return ctx.JSON(http.StatusOK, newGrammarDTO(version))
}

// saveGrammar adds a version and deletes the ones that are too old to keep.
// It returns errGrammarOutOfDate if basedOn isn't the newest version.
func (r *Router) saveGrammar(content string, basedOn int, userID int) (grammar.GrammarVersion, error) {
	var saved grammar.GrammarVersion

	err := r.inTransaction(func(tx *sql.Tx) error {
		queries := r.grammarQueries.WithTx(tx)

		newestID, err := queries.LockNewestID(r.ctx) // stays 0 if there are no versions
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if int(newestID) != basedOn {
			return errGrammarOutOfDate
		}

		result, err := queries.Create(r.ctx, grammar.CreateParams{
			Content: content,
			UserID:  sql.NullInt32{Int32: int32(userID), Valid: true},
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		saved, err = queries.ReadByID(r.ctx, int32(id))
		if err != nil {
			return err
		}

		oldestKeptID, err := queries.ReadOldestKeptID(r.ctx, GRAMMAR_VERSIONS_LIMIT-1)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // the limit isn't reached yet
		}
		if err != nil {
			return err
		}
		_, err = queries.DeleteOlderThan(r.ctx, oldestKeptID)
		return err
	})

	return saved, err
}

func (r *Router) SaveGrammar(ctx echo.Context) error {
	saveDTO := new(SaveGrammarDTO)
	if err := ctx.Bind(saveDTO); err != nil {
		errJSON := NewErrorJson(InvalidForm)
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}
	if strings.TrimSpace(saveDTO.Content) == "" {
		errJSON := NewErrorJson(GrammarEmpty)
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}
	if len(saveDTO.Content) > MAX_GRAMMAR_BYTES {
		errJSON := NewErrorJson(GrammarTooLong)
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	userID, ok := ctx.Get("userID").(int)
	if !ok {
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	version, err := r.saveGrammar(saveDTO.Content, saveDTO.BasedOn, userID)
	if errors.Is(err, errGrammarOutOfDate) {
		errJSON := NewErrorJson(GrammarOutOfDate)
		return ctx.JSON(http.StatusConflict, errJSON)
	}
	if err != nil {
		ctx.Logger().Errorf("could not save the grammar page: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	return ctx.JSON(http.StatusOK, newGrammarDTO(version))
}

func (r *Router) GetGrammarVersions(ctx echo.Context) error {
	rows, err := r.grammarQueries.ReadAll(r.ctx)
	if err != nil {
		ctx.Logger().Errorf("could not read the grammar versions: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	versions := make([]GrammarVersionDTO, len(rows))
	for i, row := range rows {
		versions[i] = GrammarVersionDTO{
			ID:       int(row.ID),
			Username: row.Username.String,
			SavedAt:  row.SavedAt,
		}
	}

	return ctx.JSON(http.StatusOK, GrammarVersionArrayDTO{Versions: versions})
}

func (r *Router) GetGrammarVersionByID(ctx echo.Context) error {
	id, err := strconv.ParseInt(ctx.Param("id"), 10, 32)
	if err != nil {
		errJSON := NewErrorJson("invalid id")
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	version, err := r.grammarQueries.ReadByID(r.ctx, int32(id))
	if errors.Is(err, sql.ErrNoRows) {
		errJSON := NewErrorJson(GrammarNotFound)
		return ctx.JSON(http.StatusNotFound, errJSON)
	}
	if err != nil {
		ctx.Logger().Errorf("could not read a grammar version: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	return ctx.JSON(http.StatusOK, newGrammarDTO(version))
}
