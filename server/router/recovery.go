package router

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	gonanoid "github.com/matoous/go-nanoid/v2"
	"wilin.info/api/database/recovery"
	"wilin.info/api/database/users"
	"wilin.info/api/server/services"
)

type RequestRecoveryDTO struct {
	Email string `json:"email" form:"email"`
}

type ChangePasswordDTO struct {
	Password string `json:"password" form:"password"`
	ID       string `param:"id"`
}

type RecoveryDTO struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	Email     string    `json:"email"`
	ExpiredAt time.Time `json:"expiredAt"`
}

type RecoveryArrayDTO struct {
	Recoveries []RecoveryDTO `json:"recoveries"`
}

func validatePassword(p string) error {
	if len(p) < MIN_PASSWORD_LENGTH {
		return errors.New(PasswordTooShort)
	}
	if len(p) > MAX_PASSWORD_LENGTH {
		return errors.New(PasswordTooLong)
	}
	return nil
}

var TIME_TO_EXPIRE = time.Minute * 15

var ID_ALPHABET = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func isExpired(t *time.Time) bool {
	return t.Before(time.Now())
}

func (r *Router) createNewRecovery(ctx echo.Context, id string, userID int) error {
	// Links that still work are kept: the user may already have been sent one
	now := time.Now()
	_, err := r.recoveryQueries.DeleteExpired(r.ctx, now)
	if err != nil {
		ctx.Logger().Errorf("failed to delete expired recoveries: %v\n", err)
	}

	expiredAt := now.Add(TIME_TO_EXPIRE)
	createParams := recovery.CreateParams{
		ID:        id,
		UserID:    int32(userID),
		ExpiredAt: expiredAt,
	}
	_, err = r.recoveryQueries.Create(r.ctx, createParams)
	return err
}

func (r *Router) RequestRecovery(ctx echo.Context) error {
	recoveryDTO := new(RequestRecoveryDTO)
	err := ctx.Bind(recoveryDTO)
	if err != nil {
		errorJSON := NewErrorJson(InvalidForm)
		return ctx.JSON(http.StatusBadRequest, errorJSON)
	}

	if !services.IsValidEmail(recoveryDTO.Email) {
		errorJSON := NewErrorJson("invalid email format")
		return ctx.JSON(http.StatusBadRequest, errorJSON)
	}

	user, err := r.userQueries.ReadUserByEmail(r.ctx, recoveryDTO.Email)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			errorJSON := NewErrorJson("invalid email")
			return ctx.JSON(http.StatusNotFound, errorJSON)
		}

		errorJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errorJSON)
	}

	recoveryID, err := gonanoid.Generate(ID_ALPHABET, 64)
	if err != nil {
		ctx.Logger().Errorf("could not generate nanoid: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	err = r.createNewRecovery(ctx, recoveryID, int(user.ID))

	if err != nil {
		ctx.Logger().Errorf("could not generate recovery: %v", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	// TODO: add logic to send recovery url to user.
	// For now, an admin copies it from GetActiveRecoveries and sends it

	return ctx.NoContent(http.StatusNoContent)
}

func (r *Router) GetActiveRecoveries(ctx echo.Context) error {
	rows, err := r.recoveryQueries.ReadActive(r.ctx, time.Now())
	if err != nil {
		ctx.Logger().Errorf("could not read recoveries: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	recoveries := make([]RecoveryDTO, len(rows))
	for i, row := range rows {
		recoveries[i] = RecoveryDTO{
			ID:        row.ID,
			Username:  row.Username,
			Email:     row.Email,
			ExpiredAt: row.ExpiredAt,
		}
	}

	return ctx.JSON(http.StatusOK, RecoveryArrayDTO{Recoveries: recoveries})
}

func (r *Router) ChangePassword(ctx echo.Context) error {
	newPasswordDTO := new(ChangePasswordDTO)
	err := ctx.Bind(newPasswordDTO)
	if err != nil {
		errJSON := NewErrorJson(InvalidForm)
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	recovery, err := r.recoveryQueries.ReadByID(r.ctx, newPasswordDTO.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			errJSON := NewErrorJson("invalid recovery id")
			return ctx.JSON(http.StatusNotFound, errJSON)
		}

		ctx.Logger().Errorf("could not find recovery item: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	if isExpired(&recovery.ExpiredAt) {
		ctx.Logger().Infof("recovery id is expired. deleting %v...\n", recovery.ID)
		_, _ = r.recoveryQueries.DeleteByID(r.ctx, recovery.ID)
		errJSON := NewErrorJson("invalid recovery id")
		return ctx.JSON(http.StatusNotFound, errJSON)
	}

	err = validatePassword(newPasswordDTO.Password)
	if err != nil {
		errJSON := NewErrorJson(err.Error())
		return ctx.JSON(http.StatusBadRequest, errJSON)
	}

	passwordHash, err := services.GeneratePasswordHash(newPasswordDTO.Password)
	if err != nil {
		ctx.Logger().Errorf("could not generate password hash: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	updateParams := users.UpdatePasswordParams{
		ID:       recovery.UserID,
		Password: passwordHash,
	}
	err = r.inTransaction(func(tx *sql.Tx) error {
		err := expectRow(r.userQueries.WithTx(tx).UpdatePassword(r.ctx, updateParams))
		if err != nil {
			return err
		}

		_, err = r.refreshTokenQueries.WithTx(tx).DeleteByUserID(r.ctx, recovery.UserID)
		if err != nil {
			return err
		}

		_, err = r.recoveryQueries.WithTx(tx).DeleteByUserID(r.ctx, recovery.UserID)
		return err
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			errJSON := NewErrorJson("invalid recovery id")
			return ctx.JSON(http.StatusNotFound, errJSON)
		}

		ctx.Logger().Errorf("could not change password: %v\n", err)
		errJSON := NewErrorJson(ServerError)
		return ctx.JSON(http.StatusInternalServerError, errJSON)
	}

	return ctx.NoContent(http.StatusNoContent)
}
