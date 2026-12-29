package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"wilin.info/api/server/services"
)

const password = "kainnanta"

type activeRefreshToken struct {
	ID        int       `json:"id"`
	Username  string    `json:"username"`
	ExpiredAt time.Time `json:"expiredAt"`
}

func (a api) activeRefreshTokens() []activeRefreshToken {
	a.t.Helper()
	var list struct {
		RefreshTokens []activeRefreshToken `json:"refreshTokens"`
	}
	must(a.t, json.Unmarshal([]byte(a.expect(admin, http.MethodGet, "/refresh-tokens", "", http.StatusOK)), &list))
	return list.RefreshTokens
}

// newAPIWithPasswords is newAPI, but with users who can log in.
func newAPIWithPasswords(t *testing.T) api {
	t.Helper()
	a := newAPI(t)
	hash, err := services.GeneratePasswordHash(password)
	must(t, err)
	_, err = a.db.Exec("UPDATE users SET password = ?", hash)
	must(t, err)
	return a
}

// browser holds the two cookies, by name.
type browser map[string]*http.Cookie

// sendCookies makes a request with exactly these cookies, whatever their path is.
func (a api) sendCookies(method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	a.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, req)
	return rec
}

func (a api) login(username string) (browser, *httptest.ResponseRecorder) {
	a.t.Helper()
	rec := a.sendCookies(http.MethodPost, "/login", fmt.Sprintf(`{"username":%q,"password":%q}`, username, password))
	if rec.Code != http.StatusOK {
		a.t.Fatalf("login as %s: got %d %s", username, rec.Code, rec.Body)
	}
	b := browser{}
	for _, cookie := range rec.Result().Cookies() {
		b[cookie.Name] = cookie
	}
	if len(b) != 2 || b[services.AuthToken] == nil || b[services.RefreshToken] == nil {
		a.t.Fatalf("got cookies %v", b)
	}
	return b, rec
}

// expectSession checks the auth token on /me and the refresh token on /refresh.
func (a api) expectSession(name string, b browser, works bool) {
	a.t.Helper()
	wantMe, wantRefresh := http.StatusUnauthorized, http.StatusUnauthorized
	if works {
		wantMe, wantRefresh = http.StatusOK, http.StatusNoContent
	}
	if got := a.sendCookies(http.MethodGet, "/me", "", b[services.AuthToken]).Code; got != wantMe {
		a.t.Errorf("%s: /me got %d, want %d", name, got, wantMe)
	}
	if got := a.sendCookies(http.MethodPost, "/refresh", "", b[services.RefreshToken]).Code; got != wantRefresh {
		a.t.Errorf("%s: /refresh got %d, want %d", name, got, wantRefresh)
	}
}

func TestLoginSetsCookies(t *testing.T) {
	a := newAPIWithPasswords(t)
	b, rec := a.login("usera")

	for name, want := range map[string]struct {
		path   string
		maxAge int
	}{
		services.AuthToken:    {"/api", 15 * 60},
		services.RefreshToken: {"/api/refresh", 31 * 24 * 60 * 60},
	} {
		cookie := b[name]
		if cookie.Path != want.path || cookie.MaxAge != want.maxAge {
			t.Errorf("%s: got path %s and max age %d, want %+v", name, cookie.Path, cookie.MaxAge, want)
		}
		if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
			t.Errorf("%s isn't protected: %s", name, cookie)
		}
		if strings.Contains(rec.Body.String(), cookie.Value) {
			t.Errorf("the body contains the %s", name)
		}
	}

	want := `{"user":{"id":1,"email":"a@test","username":"usera","role":"user"}}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("got: %s, want: %s", got, want)
	}
	a.expectSession("usera", b, true)
}

func TestRefreshGivesAWorkingAuthToken(t *testing.T) {
	a := newAPIWithPasswords(t)
	b, _ := a.login("usera")

	cookies := a.sendCookies(http.MethodPost, "/refresh", "", b[services.RefreshToken]).Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != services.AuthToken || cookies[0].Path != "/api" {
		t.Fatalf("got %v, want one auth token", cookies)
	}
	rec := a.sendCookies(http.MethodGet, "/me", "", cookies[0])
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"usera"`) {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}

	// Refreshing doesn't make more sessions, and the new token can be revoked like the first
	if got := count(t, a.db, "SELECT COUNT(*) FROM refresh_tokens"); got != 1 {
		t.Errorf("got %d rows, want 1", got)
	}
	_, err := a.db.Exec("DELETE FROM refresh_tokens")
	must(t, err)
	if got := a.sendCookies(http.MethodGet, "/me", "", cookies[0]).Code; got != http.StatusUnauthorized {
		t.Errorf("revoked: got %d", got)
	}
}

func TestTokensOnlyWorkAsTheirOwnType(t *testing.T) {
	a := newAPIWithPasswords(t)
	b, _ := a.login("usera")
	swapped := browser{
		services.AuthToken:    {Name: services.AuthToken, Value: b[services.RefreshToken].Value},
		services.RefreshToken: {Name: services.RefreshToken, Value: b[services.AuthToken].Value},
	}
	a.expectSession("swapped", swapped, false)
	a.expectSession("usera", b, true)

	// The old way of sending a token is gone
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set(echo.HeaderAuthorization, "Bearer "+b[services.AuthToken].Value)
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("Authorization header: got %d", rec.Code)
	}
}

func TestBadTokensAreRefused(t *testing.T) {
	a := newAPIWithPasswords(t)
	b, _ := a.login("usera")
	id := count(t, a.db, "SELECT id FROM refresh_tokens")

	for name, test := range map[string]struct{ user, id, minutes int }{
		"control":              {userA, id, 5},
		"expired":              {userA, id, -1},
		"no such row":          {userA, id + 1, 5},
		"someone else's row":   {admin, id, 5},
		"from before sessions": {userA, 0, 5},
	} {
		made := browser{}
		for _, tokenType := range []string{services.AuthToken, services.RefreshToken} {
			token, err := services.GenerateToken(tokenType, strconv.Itoa(test.user), int32(test.id), test.minutes)
			must(t, err)
			made[tokenType] = &http.Cookie{Name: tokenType, Value: token}
		}
		a.expectSession(name, made, name == "control")
	}

	// The id can't be changed without the secret key
	edited := browser{}
	for tokenType, cookie := range b {
		edited[tokenType] = &http.Cookie{Name: tokenType, Value: cookie.Value[:len(cookie.Value)-5] + "AAAAA"}
	}
	a.expectSession("edited", edited, false)
}

func TestLogoutEndsOnlyThatSession(t *testing.T) {
	a := newAPIWithPasswords(t)
	laptop, _ := a.login("usera")
	phone, _ := a.login("usera")

	rec := a.sendCookies(http.MethodDelete, "/refresh", "", laptop[services.AuthToken], laptop[services.RefreshToken])
	if rec.Code != http.StatusNoContent {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	deleted := map[string]string{}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.MaxAge < 0 && cookie.Value == "" {
			deleted[cookie.Name] = cookie.Path
		}
	}
	if len(deleted) != 2 || deleted[services.AuthToken] != "/api" || deleted[services.RefreshToken] != "/api/refresh" {
		t.Errorf("deleted cookies: got %v", deleted)
	}

	// Someone who copied the cookies is out too
	a.expectSession("laptop", laptop, false)
	a.expectSession("phone", phone, true)

	// The cookies still go if the session is already over, or if there never was one
	for _, cookies := range [][]*http.Cookie{{laptop[services.RefreshToken]}, {}} {
		rec := a.sendCookies(http.MethodDelete, "/refresh", "", cookies...)
		if rec.Code != http.StatusNoContent || len(rec.Result().Cookies()) != 2 {
			t.Errorf("got %d and %v", rec.Code, rec.Result().Cookies())
		}
	}
}

func TestOnlyAdminsManageRefreshTokens(t *testing.T) {
	a := newAPIWithPasswords(t)
	before := time.Now()
	laptop, _ := a.login("usera")
	phone, _ := a.login("usera")
	path := fmt.Sprintf("/refresh-tokens/%d", count(t, a.db, "SELECT MIN(id) FROM refresh_tokens"))

	for user, want := range map[int]int{guest: http.StatusUnauthorized, userA: http.StatusForbidden} {
		for method, path := range map[string]string{http.MethodGet: "/refresh-tokens", http.MethodDelete: path} {
			if response := a.expect(user, method, path, "", want); response != "" {
				t.Errorf("user %d got %s", user, response)
			}
		}
	}
	a.expectSession("laptop", laptop, true)

	list := map[int]activeRefreshToken{}
	for _, token := range a.activeRefreshTokens() {
		if token.Username == "usera" {
			list[token.ID] = token
			if left := token.ExpiredAt.Sub(before); left < 31*24*time.Hour-time.Minute || left > 31*24*time.Hour+time.Minute {
				t.Errorf("expires in %v, want 31 days", left)
			}
		}
	}
	if len(list) != 3 { // laptop, phone and the one expect made
		t.Errorf("got %v", list)
	}
	raw := a.expect(admin, http.MethodGet, "/refresh-tokens", "", http.StatusOK)
	if strings.Contains(raw, "eyJ") {
		t.Errorf("the list contains a token: %s", raw)
	}

	a.expect(admin, http.MethodDelete, path, "", http.StatusNoContent)
	a.expectSession("laptop", laptop, false)
	a.expectSession("phone", phone, true)

	a.expect(admin, http.MethodDelete, path, "", http.StatusNotFound)
	a.expect(admin, http.MethodDelete, "/refresh-tokens/abc", "", http.StatusBadRequest)
}

func TestExpiredRefreshTokensAreNotListed(t *testing.T) {
	a := newAPIWithPasswords(t)
	_, err := a.db.Exec("INSERT INTO refresh_tokens (id, user_id, expired_at) VALUES (99, ?, ?)", userA, time.Now().Add(-time.Minute))
	must(t, err)

	if list := a.activeRefreshTokens(); len(list) != 1 || list[0].Username != "admin" {
		t.Errorf("got %+v, want only the admin's", list)
	}

	// The next login clears it out
	a.login("userb")
	if got := count(t, a.db, "SELECT COUNT(*) FROM refresh_tokens WHERE id = 99"); got != 0 {
		t.Error("the expired row is still there")
	}
}

func TestNewPasswordEndsEverySession(t *testing.T) {
	a := newAPIWithPasswords(t)
	laptop, _ := a.login("usera")
	phone, _ := a.login("usera")
	other, _ := a.login("userb")

	a.requestRecovery("a@test")
	link := "/recovery/" + a.activeRecoveries()[0].ID
	a.expect(guest, http.MethodPost, link, `{"password":"short"}`, http.StatusBadRequest)
	a.expectSession("laptop, after a refused password", laptop, true)

	a.expect(guest, http.MethodPost, link, `{"password":"somethingelse"}`, http.StatusNoContent)
	a.expectSession("laptop", laptop, false)
	a.expectSession("phone", phone, false)
	a.expectSession("someone else", other, true)
	a.expectLogin("usera", "somethingelse", http.StatusOK)
	a.expectLogin("usera", password, http.StatusUnauthorized)
}

// If the sessions can't be ended, the password must not change either.
func TestNewPasswordIsAllOrNothing(t *testing.T) {
	a := newAPIWithPasswords(t)
	a.requestRecovery("a@test")
	link := "/recovery/" + a.activeRecoveries()[0].ID

	_, err := a.db.Exec("RENAME TABLE refresh_tokens TO hidden")
	must(t, err)
	a.expect(guest, http.MethodPost, link, `{"password":"somethingelse"}`, http.StatusInternalServerError)
	_, err = a.db.Exec("RENAME TABLE hidden TO refresh_tokens")
	must(t, err)

	a.expectLogin("usera", password, http.StatusOK)
	a.expect(guest, http.MethodPost, link, `{"password":"somethingelse"}`, http.StatusNoContent)
}

// A broken database must not look like a revoked token, or the browser would log out.
func TestBrokenDatabaseIsNotALogout(t *testing.T) {
	a := newAPIWithPasswords(t)
	b, _ := a.login("usera")
	_, err := a.db.Exec("RENAME TABLE refresh_tokens TO hidden")
	must(t, err)

	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		rec := a.sendCookies(method, "/refresh", "", b[services.RefreshToken])
		if rec.Code != http.StatusInternalServerError || len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s: got %d and %v", method, rec.Code, rec.Result().Cookies())
		}
	}
}
