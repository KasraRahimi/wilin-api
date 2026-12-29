package router

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
	"wilin.info/api/database/refreshtoken"
	"wilin.info/api/server/services"
)

// RefreshTokenDTO describes a refresh token to an admin. It never holds the token itself.
type RefreshTokenDTO struct {
	ID        int       `json:"id"`
	Username  string    `json:"username"`
	ExpiredAt time.Time `json:"expiredAt"`
}

type RefreshTokenArrayDTO struct {
	RefreshTokens []RefreshTokenDTO `json:"refreshTokens"`
}

var errNoSession = errors.New("no session")

// readSession returns the database row behind the request's auth or refresh token.
// Both tokens carry the id of the refresh token's row, so deleting it stops both at once.
// It returns errNoSession if the token is missing, invalid, of the wrong type or revoked.
func (r *Router) readSession(ctx echo.Context, tokenType string) (refreshtoken.RefreshToken, error) {
	none := refreshtoken.RefreshToken{}

	cookie, err := ctx.Cookie(tokenType)
	if err != nil {
		return none, errNoSession
	}

	claims, err := services.ParseToken(cookie.Value, tokenType)
	if err != nil {
		return none, errNoSession
	}

	userID, err := strconv.Atoi(claims.Subject)
	if err != nil {
		return none, errNoSession
	}

	session, err := r.refreshTokenQueries.ReadByIDAndUser(r.ctx, refreshtoken.ReadByIDAndUserParams{
		ID:     claims.RefreshTokenID,
		UserID: int32(userID),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return none, errNoSession
	}
	return session, err
}

func (r *Router) deleteExpiredSessions(ctx echo.Context) {
	_, err := r.refreshTokenQueries.DeleteExpired(r.ctx, time.Now())
	if err != nil {
		ctx.Logger().Errorf("failed to delete expired refresh tokens: %v\n", err)
	}
}

// createSession saves a new refresh token for the user and returns its id.
func (r *Router) createSession(userID int32) (int32, error) {
	result, err := r.refreshTokenQueries.Create(r.ctx, refreshtoken.CreateParams{
		UserID:    userID,
		ExpiredAt: time.Now().Add(time.Minute * TIME_TO_REFRESH_EXPIRE_MINUTES),
	})
	if err != nil {
		return 0, err
	}

	id, err := result.LastInsertId()
	return int32(id), err
}

func (r *Router) GetActiveRefreshTokens(ctx echo.Context) error {
	rows, err := r.refreshTokenQueries.ReadAllActive(r.ctx, time.Now())
	if err != nil {
		ctx.Logger().Errorf("could not read refresh tokens: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	refreshTokens := make([]RefreshTokenDTO, len(rows))
	for i, row := range rows {
		refreshTokens[i] = RefreshTokenDTO{
			ID:        int(row.ID),
			Username:  row.Username,
			ExpiredAt: row.ExpiredAt,
		}
	}

	return ctx.JSON(http.StatusOK, RefreshTokenArrayDTO{RefreshTokens: refreshTokens})
}

func (r *Router) RevokeRefreshToken(ctx echo.Context) error {
	id, err := strconv.ParseInt(ctx.Param("id"), 10, 32)
	if err != nil {
		errJSON := NewErrorJson("invalid id")
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	err = expectRow(r.refreshTokenQueries.DeleteByID(r.ctx, int32(id)))
	if errors.Is(err, sql.ErrNoRows) {
		errJSON := NewErrorJson("invalid id")
		return ctx.JSON(http.StatusNotFound, errJSON)
	}
	if err != nil {
		ctx.Logger().Errorf("could not delete refresh token: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	return ctx.NoContent(http.StatusNoContent)
}
