package integration

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// Exercise the cookie boundary using a fresh RPC connection for each code.
func TestBrowserLogin(t *testing.T) {
	h, stop, err := server.New(t.Context(), http.NotFoundHandler(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	srv := httptest.NewServer(h)
	defer srv.Close()
	dial := func() *testkit.Client {
		c, err := testkit.Dial(srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		return c
	}
	c := dial()
	state, err := c.Enter("Marta", "example-123", true)
	if err != nil {
		t.Fatal(err)
	}
	var cookie *http.Cookie
	web := srv
	marker := "1"
	post := func(action, origin, body string, status int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "POST", web.URL+"/auth/"+action, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		if marker != "" {
			req.Header.Set("X-Seagull", marker)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := web.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != status || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatal(action, resp.StatusCode)
		}
		if cs := resp.Cookies(); len(cs) > 0 {
			cookie = cs[0]
		}
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	post("restore", srv.URL, "", 204)
	post("save", "", state.Ticket, 403)
	marker = ""
	post("save", srv.URL, state.Ticket, 403)
	marker = "1"
	post("save", srv.URL, "", 400)
	post("save", srv.URL, strings.Repeat("a", 129), 400)
	post("save", srv.URL, "invalid", 401)
	if cookie != nil {
		t.Fatal("rejected request set a cookie")
	}
	web = httptest.NewTLSServer(h)
	defer web.Close()
	post("save", strings.Replace(web.URL, "https:", "http:", 1), state.Ticket, 403)
	post("save", web.URL, state.Ticket, 204)
	if cookie == nil || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/auth/" || cookie.Expires.IsZero() {
		t.Fatal("missing TLS cookie attributes")
	}
	post("clear", web.URL, "", 204)
	if cookie.MaxAge >= 0 || !cookie.Secure || cookie.Value != "" {
		t.Fatal("TLS cookie not cleared")
	}
	web, cookie = srv, nil
	post("save", srv.URL, state.Ticket, 204)
	if cookie == nil || cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/auth/" {
		t.Fatal("bad auth cookie")
	}
	post("restore", "https://other.invalid", "", 403)
	code := post("restore", srv.URL, "", 200)
	if !strings.HasPrefix(code, "web.") || strings.Contains(code, state.Ticket) {
		t.Fatal("invalid exchange")
	}
	if _, err := dial().Resume(code); err != nil {
		t.Fatal(err)
	}
	if _, err := dial().Resume(code); err == nil {
		t.Fatal("code used twice")
	}
	stale := post("restore", srv.URL, "", 200)
	if err := c.Logout(false); err != nil {
		t.Fatal(err)
	}
	if _, err := dial().Resume(stale); err == nil {
		t.Fatal("code survived logout")
	}
	post("restore", srv.URL, "", 204)
	if cookie.MaxAge >= 0 {
		t.Fatal("cookie not cleared")
	}
}
