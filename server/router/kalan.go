package router

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"wilin.info/api/database/kalan"

	"github.com/labstack/echo/v4"
)

type KalanDTO struct {
	ID    int    `json:"id" form:"id"`
	Entry string `json:"entry" form:"entry"`
	Pos   string `json:"pos" form:"pos"`
	Gloss string `json:"gloss" form:"gloss"`
	Notes string `json:"notes" form:"notes"`
	// A pointer to tell "not sent" (nil, left as they are) from "sent empty" (removed).
	// Lists of words leave it out.
	Sources *[]SourceDTO `json:"sources,omitempty"`
}

func NewKalanDTO(id int, entry string, pos string, gloss string, notes string) KalanDTO {
	return KalanDTO{
		ID:    id,
		Entry: entry,
		Pos:   pos,
		Gloss: gloss,
		Notes: notes,
	}
}

func validateKalanJson(kalan *KalanDTO) error {
	if kalan.Entry == "" {
		return ErrNoEntry
	}
	if kalan.Pos == "" {
		return ErrNoPos
	}
	if kalan.Gloss == "" {
		return ErrNoGloss
	}
	if kalan.ID == 0 {
		return ErrNoId
	}
	return nil
}

type KalanArrayDTO struct {
	Kalans     []KalanDTO `json:"kalans"`
	Page       int        `json:"page"`
	KalanCount int        `json:"kalanCount"`
	PageCount  int        `json:"pageCount"`
}

func (arr *KalanArrayDTO) AddKalan(kalan KalanDTO) {
	arr.Kalans = append(arr.Kalans, kalan)
}

type KalanIDParam struct {
	ID int `param:"id"`
}

type SearchQueryDTO struct {
	Search string `query:"search"`
	Fields string `query:"fields"`
	Sort   string `query:"sort"`
	Page   int    `query:"page"`
}

type Fields struct {
	IsEntry bool
	IsPos   bool
	IsGloss bool
	IsNotes bool
}

const PAGE_SIZE = 100

func getPageCount(kalanCount int, pageSize int) int {
	return ((kalanCount - 1) / pageSize) + 1
}

func NewFields(fieldsArray []string) Fields {
	if len(fieldsArray) < 1 {
		return Fields{
			IsEntry: true,
			IsPos:   true,
			IsGloss: true,
			IsNotes: true,
		}
	}
	var fields Fields
	fields.IsEntry = slices.Contains(fieldsArray, "entry")
	fields.IsPos = slices.Contains(fieldsArray, "pos")
	fields.IsGloss = slices.Contains(fieldsArray, "gloss")
	fields.IsNotes = slices.Contains(fieldsArray, "notes")
	return fields
}

// Define the Handlers for the kalan related routes

func (r *Router) GetAllKalan(ctx echo.Context) error {
	var kalanArrayDTO KalanArrayDTO

	kalans, err := r.kalanQueries.ReadKalan(r.ctx)
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson("Failed to fetch words"))
	}

	for _, kalan := range kalans {
		kalanDTO := NewKalanDTO(int(kalan.ID), kalan.Entry, kalan.Pos, kalan.Gloss, kalan.Notes)
		kalanArrayDTO.AddKalan(kalanDTO)
	}

	return ctx.JSON(http.StatusOK, kalanArrayDTO)
}

func (r *Router) GetKalanByID(ctx echo.Context) error {
	var kalanID KalanIDParam
	err := ctx.Bind(&kalanID)
	if err != nil {
		errJSON := NewErrorJson("invalid id")
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	kalan, err := r.kalanQueries.ReadKalanById(r.ctx, int32(kalanID.ID))
	if err != nil {
		var errJSON ErrorJson
		var statusCode int

		if errors.Is(err, sql.ErrNoRows) {
			errJSON = NewErrorJson("invalid word, does not exist")
			statusCode = http.StatusNotFound
		} else {
			errJSON = NewErrorJson("could not fetch word")
			statusCode = http.StatusInternalServerError
		}

		return ctx.JSON(statusCode, errJSON)
	}

	sources, err := r.readSources(r.derivationQueries, []int32{kalan.ID})
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson("could not fetch word"))
	}

	kalanDTO := NewKalanDTO(int(kalan.ID), kalan.Entry, kalan.Pos, kalan.Gloss, kalan.Notes)
	kalanSources := sourcesOf(sources, kalan.ID)
	kalanDTO.Sources = &kalanSources
	return ctx.JSON(http.StatusOK, kalanDTO)
}

func (r *Router) GetKalanBySearch(ctx echo.Context) error {
	var searchQueryDTO SearchQueryDTO
	err := ctx.Bind(&searchQueryDTO)
	if err != nil {
		return ctx.JSON(http.StatusBadRequest, NewErrorJson("Invalid search"))
	}

	fields := NewFields(splitQuery(searchQueryDTO.Fields))

	// pages start at 1
	page := searchQueryDTO.Page - 1
	if page < 0 {
		page = 0
	}

	searchParams := kalan.ReadKalanBySearchParams{
		Search:  searchQueryDTO.Search,
		Isentry: fields.IsEntry,
		Ispos:   fields.IsPos,
		Isgloss: fields.IsGloss,
		Isnotes: fields.IsNotes,
		Sort:    searchQueryDTO.Sort,
		Limit:   PAGE_SIZE,
		Offset:  int32(PAGE_SIZE * page),
	}

	kalans, err := r.kalanQueries.ReadKalanBySearch(r.ctx, searchParams)
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson("Could not fetch words"))
	}

	var kalanArrayDTO KalanArrayDTO
	for _, kalan := range kalans {
		kalanDTO := NewKalanDTO(int(kalan.ID), kalan.Entry, kalan.Pos, kalan.Gloss, kalan.Notes)
		kalanArrayDTO.AddKalan(kalanDTO)
	}

	searchCountParams := kalan.ReadKalanSearchCountParams{
		Search:  searchParams.Search,
		Isentry: searchParams.Isentry,
		Ispos:   searchParams.Ispos,
		Isgloss: searchParams.Isgloss,
		Isnotes: searchParams.Isnotes,
	}
	kalanCount, err := r.kalanQueries.ReadKalanSearchCount(r.ctx, searchCountParams)
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson("Could not fetch words"))
	}

	pageCount := getPageCount(int(kalanCount), PAGE_SIZE)

	kalanArrayDTO.Page = searchQueryDTO.Page
	kalanArrayDTO.KalanCount = int(kalanCount)
	kalanArrayDTO.PageCount = pageCount

	return ctx.JSON(http.StatusOK, kalanArrayDTO)
}

func (r *Router) AddKalan(ctx echo.Context) error {
	var kalanDTO KalanDTO
	err := ctx.Bind(&kalanDTO)
	if err != nil {
		errJSON := NewErrorJson(ErrInvalidFormat.Error())
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	err = validateKalanJson(&kalanDTO)
	if err != nil && !errors.Is(err, ErrNoId) {
		errJSON := NewErrorJson(err.Error())
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	createParams := kalan.CreateKalanParams{
		Entry: kalanDTO.Entry,
		Pos:   kalanDTO.Pos,
		Gloss: kalanDTO.Gloss,
		Notes: kalanDTO.Notes,
	}

	err = r.inTransaction(func(tx *sql.Tx) error {
		result, err := r.kalanQueries.WithTx(tx).CreateKalan(r.ctx, createParams)
		if err != nil {
			return err
		}
		kalanID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		kalanDTO.ID = int(kalanID)
		return r.replaceSources(tx, int32(kalanID), kalanDTO.Sources, onlyApproved)
	})
	if err != nil {
		return saveFailed(ctx, err, "could not add kalan to database")
	}

	return ctx.JSON(http.StatusCreated, kalanDTO)
}

func (r *Router) UpdateKalan(ctx echo.Context) error {
	var kalanDTO KalanDTO
	err := ctx.Bind(&kalanDTO)
	if err != nil {
		errJSON := NewErrorJson(ErrInvalidFormat.Error())
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	err = validateKalanJson(&kalanDTO)
	if err != nil {
		errJSON := NewErrorJson(err.Error())
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	updateParams := kalan.UpdateKalanParams{
		Entry: kalanDTO.Entry,
		Pos:   kalanDTO.Pos,
		Gloss: kalanDTO.Gloss,
		Notes: kalanDTO.Notes,
		ID:    int32(kalanDTO.ID),
	}

	err = r.inTransaction(func(tx *sql.Tx) error {
		result, err := r.kalanQueries.WithTx(tx).UpdateKalan(r.ctx, updateParams)
		if err := expectRow(result, err); err != nil {
			return err
		}
		return r.replaceSources(tx, updateParams.ID, kalanDTO.Sources, onlyApproved)
	})
	if errors.Is(err, sql.ErrNoRows) {
		errMsg := fmt.Sprintf("no kalan with id=%v", kalanDTO.ID)
		errJSON := NewErrorJson(errMsg)
		return ctx.JSON(http.StatusNotFound, errJSON)
	}
	if err != nil {
		return saveFailed(ctx, err, "could not update kalan")
	}

	return ctx.JSON(http.StatusOK, kalanDTO)
}

func (r *Router) DeleteKalan(ctx echo.Context) error {
	var kalanIDParam KalanIDParam
	err := ctx.Bind(&kalanIDParam)
	if err != nil {
		errJSON := NewErrorJson(ErrInvalidFormat.Error())
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	result, err := r.kalanQueries.DeleteKalan(r.ctx, int32(kalanIDParam.ID))
	if err != nil {
		errJSON := NewErrorJson("could not delete kalan")
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		errJSON := NewErrorJson("could not delete kalan")
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	if rowsAffected < 1 {
		errMsg := fmt.Sprintf("no kalan with id=%v", kalanIDParam.ID)
		errJSON := NewErrorJson(errMsg)
		return ctx.JSON(http.StatusNotFound, errJSON)
	}

	return ctx.NoContent(http.StatusNoContent)
}
