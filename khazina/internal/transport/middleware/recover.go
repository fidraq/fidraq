package middleware

import (
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
)

func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			caught := recover()
			if caught == nil {
				return
			}
			if err, ok := caught.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(caught)
			}
			alerts.Raise(r.Context(), alerts.Alert{
				Kind:    alerts.InternalError,
				Message: "a request panicked",
				Err:     fmt.Errorf("%v", caught),
				Fields:  map[string]string{"stack": string(debug.Stack())},
			})
			w.WriteHeader(http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}
