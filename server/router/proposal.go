package router

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"
	"wilin.info/api/database/proposal"
	"wilin.info/api/server/services"
)

type ProposalIDDTO struct {
	ID int `param:"id"`
}

type ProposalDTO struct {
	Id         int    `json:"id" form:"id"`
	ProposedBy int    `json:"proposedBy" form:"proposedBy"`
	Username   string `json:"username,omitempty" form:"username"`
	Entry      string `json:"entry" form:"entry"`
	Pos        string `json:"pos" form:"pos"`
	Gloss      string `json:"gloss" form:"gloss"`
	Notes      string `json:"notes" form:"notes"`
	// See KalanDTO
	Sources *[]SourceDTO `json:"sources,omitempty"`
}

// ApproveProposalDTO is the body of PATCH /proposal/:id.
// The fields are pointers to tell "not sent" (nil, left as it is) from "sent empty".
type ApproveProposalDTO struct {
	ID         int     `param:"id" json:"-"`
	IsApproved *bool   `json:"isApproved" form:"isApproved"`
	Entry      *string `json:"entry" form:"entry"`
	Pos        *string `json:"pos" form:"pos"`
	Gloss      *string `json:"gloss" form:"gloss"`
	Notes      *string `json:"notes" form:"notes"`

	Sources *[]SourceDTO `json:"sources"`
}

func valueOr(sent *string, current string) string {
	if sent == nil {
		return current
	}
	return *sent
}

func validateProposalJSON(dto *ProposalDTO) error {
	if dto.Entry == "" {
		return ErrNoEntry
	}
	if dto.Pos == "" {
		return ErrNoPos
	}
	if dto.Gloss == "" {
		return ErrNoGloss
	}
	if dto.Id == 0 {
		return ErrNoId
	}
	return nil
}

type ProposalArrDTO struct {
	Proposals []ProposalDTO `json:"proposals"`
}

func (pArr *ProposalArrDTO) AddProposal(p ProposalDTO) {
	pArr.Proposals = append(pArr.Proposals, p)
}

func proposalNotFound(ctx echo.Context, id int) error {
	errJSON := NewErrorJson(fmt.Sprintf("no proposal with id=%v", id))
	return ctx.JSON(http.StatusNotFound, errJSON)
}

func (r *Router) GetAllProposals(ctx echo.Context) error {
	proposals, err := r.proposalQueries.ReadAllProposalsWithUsername(r.ctx)
	if err != nil {
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	// An empty slice, not a nil one, so that the JSON is [] and not null
	proposalArrDTO := ProposalArrDTO{Proposals: []ProposalDTO{}}

	for _, p := range proposals {
		proposalDto := ProposalDTO{
			Id:         int(p.ID),
			ProposedBy: int(p.ProposedBy.Int32),
			Username:   p.Username,
			Entry:      p.Entry,
			Pos:        p.Pos,
			Gloss:      p.Gloss,
			Notes:      p.Notes,
		}
		proposalArrDTO.AddProposal(proposalDto)
	}

	return ctx.JSON(http.StatusOK, proposalArrDTO)
}

func (r *Router) PostProposal(ctx echo.Context) error {
	userID, ok := ctx.Get("userID").(int)
	if !ok {
		return ctx.NoContent(http.StatusUnauthorized)
	}

	proposalDTO := new(ProposalDTO)
	err := ctx.Bind(proposalDTO)
	if err != nil {
		errJSON := NewErrorJson(InvalidForm)
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	err = validateProposalJSON(proposalDTO)
	if err != nil && !errors.Is(err, ErrNoId) {
		errJSON := NewErrorJson(err.Error())
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	createParams := proposal.CreateProposalParams{
		ProposedBy: sql.NullInt32{Int32: int32(userID), Valid: true},
		Entry:      proposalDTO.Entry,
		Pos:        proposalDTO.Pos,
		Gloss:      proposalDTO.Gloss,
		Notes:      proposalDTO.Notes,
	}
	err = r.inTransaction(func(tx *sql.Tx) error {
		result, err := r.proposalQueries.WithTx(tx).CreateProposal(r.ctx, createParams)
		if err != nil {
			return err
		}
		proposalID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		proposalDTO.Id = int(proposalID)
		return r.replaceSources(tx, int32(proposalID), proposalDTO.Sources, approvedOrBy(int32(userID)))
	})
	if err != nil {
		return saveFailed(ctx, err, ServerError)
	}

	proposalDTO.ProposedBy = userID

	return ctx.JSON(http.StatusCreated, proposalDTO)
}

func (r *Router) GetMyProposals(ctx echo.Context) error {
	userID, ok := ctx.Get("userID").(int)
	if !ok {
		return ctx.NoContent(http.StatusUnauthorized)
	}

	proposals, err := r.proposalQueries.ReadProposalsByUserIDWithUsername(r.ctx, int32(userID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	proposalArrDTO := ProposalArrDTO{Proposals: []ProposalDTO{}}
	for _, proposal := range proposals {
		proposalDTO := ProposalDTO{
			Id:         int(proposal.ID),
			ProposedBy: int(proposal.ProposedBy.Int32),
			Username:   proposal.Username,
			Entry:      proposal.Entry,
			Pos:        proposal.Pos,
			Gloss:      proposal.Gloss,
			Notes:      proposal.Notes,
		}
		proposalArrDTO.AddProposal(proposalDTO)
	}

	return ctx.JSON(http.StatusOK, proposalArrDTO)
}

// readViewableProposal returns the proposal if this user may see it. If not, it has already
// answered the request, and returns nil with what the handler must return.
func (r *Router) readViewableProposal(ctx echo.Context, id int) (*proposal.ReadProposalByIDWithUsernameRow, error) {
	userID, ok := ctx.Get("userID").(int)
	if !ok {
		return nil, ctx.NoContent(http.StatusUnauthorized)
	}

	user, err := r.userQueries.ReadUserByID(r.ctx, int32(userID))
	if err != nil {
		ctx.Logger().Errorf("could not fetch user: %v", err.Error())
		errJSON := NewErrorJson(ServerError)
		return nil, ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	proposal, err := r.proposalQueries.ReadProposalByIDWithUsername(r.ctx, int32(id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, proposalNotFound(ctx, id)
		}
		ctx.Logger().Errorf("could not fetch proposal: %v", err.Error())
		errJSON := NewErrorJson(ServerError)
		return nil, ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	userRole := services.NewRole(user.Role)
	isUserOwner := userRole.Can(services.PERMISSION_VIEW_SELF_PROPOSAL) && user.ID == proposal.ProposedBy.Int32
	isUserAdmin := userRole.Can(services.PERMISSION_VIEW_ALL_PROPOSAL)

	if !isUserOwner && !isUserAdmin {
		return nil, ctx.NoContent(http.StatusForbidden)
	}

	return &proposal, nil
}

func (r *Router) GetProposalByID(ctx echo.Context) error {
	params := ProposalIDDTO{}
	err := ctx.Bind(&params)
	if err != nil {
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	proposal, answer := r.readViewableProposal(ctx, params.ID)
	if proposal == nil {
		return answer
	}

	sources, err := r.readSources(r.derivationQueries, []int32{proposal.ID})
	if err != nil {
		ctx.Logger().Errorf("could not fetch sources: %v", err.Error())
		return ctx.JSON(http.StatusInternalServerError, NewErrorJson(ServerError))
	}
	proposalSources := sourcesOf(sources, proposal.ID)

	proposalDTO := ProposalDTO{
		Id:         int(proposal.ID),
		ProposedBy: int(proposal.ProposedBy.Int32),
		Username:   proposal.Username,
		Entry:      proposal.Entry,
		Pos:        proposal.Pos,
		Gloss:      proposal.Gloss,
		Notes:      proposal.Notes,
		Sources:    &proposalSources,
	}

	return ctx.JSON(http.StatusOK, proposalDTO)
}

func (r *Router) UpdateProposal(ctx echo.Context) error {
	proposalDTO := ProposalDTO{}
	err := ctx.Bind(&proposalDTO)
	if err != nil {
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	err = validateProposalJSON(&proposalDTO)
	if err != nil {
		errJSON := NewErrorJson(err.Error())
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	userID, ok := ctx.Get("userID").(int)
	if !ok {
		return ctx.NoContent(http.StatusUnauthorized)
	}

	user, err := r.userQueries.ReadUserByID(r.ctx, int32(userID))
	if err != nil {
		ctx.Logger().Errorf("could not fetch user: %v", err.Error())
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	prop, err := r.proposalQueries.ReadProposalByIDWithUsername(r.ctx, int32(proposalDTO.Id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return proposalNotFound(ctx, proposalDTO.Id)
		}
		ctx.Logger().Errorf("could not fetch proposal: %v", err.Error())
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	userRole := services.NewRole(user.Role)
	isUserOwner := userRole.Can(services.PERMISSION_MODIFY_SELF_PROPOSAL) && user.ID == prop.ProposedBy.Int32
	isUserAdmin := userRole.Can(services.PERMISSION_MODIFY_ALL_PROPOSAL)

	if !isUserOwner && !isUserAdmin {
		return ctx.NoContent(http.StatusForbidden)
	}

	updateParams := proposal.UpdateParams{
		Entry: proposalDTO.Entry,
		Pos:   proposalDTO.Pos,
		Gloss: proposalDTO.Gloss,
		Notes: proposalDTO.Notes,
		ID:    int32(proposalDTO.Id),
	}

	// The sources can be other proposals by whoever made this one, even if an admin edits it
	rule := approvedOrBy(prop.ProposedBy.Int32)
	err = r.inTransaction(func(tx *sql.Tx) error {
		result, err := r.proposalQueries.WithTx(tx).Update(r.ctx, updateParams)
		if err := expectRow(result, err); err != nil {
			return err
		}
		return r.replaceSources(tx, updateParams.ID, proposalDTO.Sources, rule)
	})
	// It may have been approved or deleted since it was read above
	if errors.Is(err, sql.ErrNoRows) {
		return proposalNotFound(ctx, proposalDTO.Id)
	}
	if err != nil {
		return saveFailed(ctx, err, ServerError)
	}

	proposalDTO.ProposedBy = int(prop.ProposedBy.Int32)
	proposalDTO.Username = prop.Username

	return ctx.JSON(http.StatusOK, proposalDTO)
}

func (r *Router) ApproveProposal(ctx echo.Context) error {
	dto := ApproveProposalDTO{}
	err := ctx.Bind(&dto)
	if err != nil {
		errJSON := NewErrorJson(InvalidForm)
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	if dto.IsApproved == nil || !*dto.IsApproved {
		errJSON := NewErrorJson("isApproved must be true")
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	current, err := r.proposalQueries.ReadProposalByIDWithUsername(r.ctx, int32(dto.ID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return proposalNotFound(ctx, dto.ID)
		}
		ctx.Logger().Errorf("could not fetch proposal: %v", err.Error())
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	word := NewKalanDTO(
		dto.ID,
		valueOr(dto.Entry, current.Entry),
		valueOr(dto.Pos, current.Pos),
		valueOr(dto.Gloss, current.Gloss),
		valueOr(dto.Notes, current.Notes),
	)
	err = validateKalanJson(&word)
	if err != nil {
		errJSON := NewErrorJson(err.Error())
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	word.Sources = dto.Sources
	err = r.inTransaction(func(tx *sql.Tx) error {
		result, err := r.proposalQueries.WithTx(tx).Approve(r.ctx, proposal.ApproveParams{
			Entry: word.Entry,
			Pos:   word.Pos,
			Gloss: word.Gloss,
			Notes: word.Notes,
			ID:    int32(word.ID),
		})
		if err := expectRow(result, err); err != nil {
			return err
		}
		if err := r.replaceSources(tx, int32(word.ID), word.Sources, onlyApproved); err != nil {
			return err
		}

		// If the sources weren't sent, the ones it already has may still be pending
		pending, err := r.derivationQueries.WithTx(tx).CountPendingSources(r.ctx, int32(word.ID))
		if err != nil {
			return err
		}
		if pending > 0 {
			return ErrSourceNotApproved
		}
		return nil
	})
	// It may have been approved or deleted since it was read above
	if errors.Is(err, sql.ErrNoRows) {
		return proposalNotFound(ctx, dto.ID)
	}
	if err != nil {
		return saveFailed(ctx, err, ServerError)
	}

	return ctx.JSON(http.StatusOK, word)
}

func (r *Router) DeleteProposal(ctx echo.Context) error {
	params := ProposalIDDTO{}
	err := ctx.Bind(&params)
	if err != nil {
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	userID, ok := ctx.Get("userID").(int)
	if !ok {
		return ctx.NoContent(http.StatusUnauthorized)
	}

	user, err := r.userQueries.ReadUserByID(r.ctx, int32(userID))
	if err != nil {
		ctx.Logger().Errorf("could not fetch user: %v", err.Error())
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	proposal, err := r.proposalQueries.ReadProposalByIDWithUsername(r.ctx, int32(params.ID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return proposalNotFound(ctx, params.ID)
		}
		ctx.Logger().Errorf("could not fetch proposal: %v", err.Error())
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	userRole := services.NewRole(user.Role)
	isUserOwner := userRole.Can(services.PERMISSION_DELETE_SELF_PROPOSAL) && user.ID == proposal.ProposedBy.Int32
	isUserAdmin := userRole.Can(services.PERMISSION_DELETE_ALL_PROPOSAL)

	if !isUserOwner && !isUserAdmin {
		return ctx.NoContent(http.StatusForbidden)
	}

	_, err = r.proposalQueries.Delete(r.ctx, int32(params.ID))
	if err != nil {
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	return ctx.NoContent(http.StatusNoContent)
}
