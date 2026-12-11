package dashboard

import (
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"
)

const (
	SessionCookie = "__Host-fidraq_session"
	SignInCookie  = "__Host-fidraq_sign_in"
)

func Cookie(ctx context.Context, name string) string {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return ""
	}
	request := http.Request{Header: http.Header{"Cookie": info.RequestHeader().Values("Cookie")}}
	cookie, err := request.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func SetCookie(ctx context.Context, name, value string, expires time.Time) {
	write(ctx, &http.Cookie{Name: name, Value: value, Path: "/", Expires: expires.UTC(), Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

func ClearCookie(ctx context.Context, name string) {
	write(ctx, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

func write(ctx context.Context, cookie *http.Cookie) {
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		info.ResponseHeader().Add("Set-Cookie", cookie.String())
	}
}
