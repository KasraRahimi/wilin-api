package router

import (
	"net/http"

	"github.com/labstack/echo/v4"
	"wilin.info/api/server/services"
)

// The browser only sends a cookie to URLs under its path. These are the paths the browser
// sees, so they start with /api.
//
// The refresh token's path must not cover the other routes: it's only needed to refresh and log out.
var cookiePaths = map[string]string{
	services.AuthToken:    "/api",
	services.RefreshToken: "/api/refresh",
}

func newTokenCookie(tokenType string, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     tokenType,
		Value:    value,
		Path:     cookiePaths[tokenType],
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	}
}

func setTokenCookie(ctx echo.Context, tokenType string, token string, expireMinutes int) {
	ctx.SetCookie(newTokenCookie(tokenType, token, expireMinutes*60))
}

func deleteTokenCookies(ctx echo.Context) {
	for tokenType := range cookiePaths {
		ctx.SetCookie(newTokenCookie(tokenType, "", -1))
	}
}
