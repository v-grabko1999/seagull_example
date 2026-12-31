package server

import (
	"io"
	"net/http"

	"github.com/v-grabko1999/seagull_example/internal/service"
)

// The browser keeps the long-lived credential in an HttpOnly cookie. A cookie
// can be exchanged for a short-lived, single-use RPC ticket only same-origin.
func device(accounts *service.Accounts) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != scheme+"://"+r.Host || r.Header.Get("X-Seagull") != "1" {
			http.Error(w, "Origin", http.StatusForbidden)
			return
		}
		cookie := &http.Cookie{Name: "seagull_device", Path: "/auth/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: -1}
		switch r.PathValue("action") {
		case "save":
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128))
			if err != nil || len(body) == 0 {
				http.Error(w, "Ticket", 400)
				return
			}
			expires, err := accounts.DeviceExpiry(r.Context(), string(body))
			if err != nil {
				http.Error(w, "Ticket", 401)
				return
			}
			cookie.Value = string(body)
			cookie.Expires = expires
			cookie.MaxAge = 0
		case "restore":
			c, err := r.Cookie(cookie.Name)
			if err != nil {
				w.WriteHeader(204)
				return
			}
			ticket, err := accounts.DeviceTicket(r.Context(), c.Value)
			if err != nil {
				http.Error(w, "Storage", http.StatusServiceUnavailable)
				return
			}
			if ticket != "" {
				w.Header().Set("Content-Type", "text/plain")
				_, _ = io.WriteString(w, ticket)
				return
			}
		case "clear":
		default:
			http.NotFound(w, r)
			return
		}
		http.SetCookie(w, cookie)
		w.WriteHeader(204)
	}
}
