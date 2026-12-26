package middleware

import (
	"context"
	"net/http"
	"regexp"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
)

type requestIDKey struct{}

var clientRequestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := publicid.Encode(publicid.Request, uuid.New())
		w.Header().Set("Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func clientRequestID(r *http.Request) string {
	values := r.Header.Values("X-Request-Id")
	if len(values) != 1 || !clientRequestIDPattern.MatchString(values[0]) {
		return ""
	}
	return values[0]
}
