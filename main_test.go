package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSignIn(t *testing.T) {
	g, err := newLoginGate("ada", "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, user, pass, origin string, c *http.Cookie) *httptest.ResponseRecorder {
		form := url.Values{"username": {user}, "password": {pass}, "next": {"/?code=a-b-c"}}
		r := httptest.NewRequest(method, "https://site.test"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "text/html")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	if w := do("GET", "/check", "", "", "", nil); w.Code != 401 {
		t.Fatal("signed-out check", w.Code)
	}
	if w := do("GET", "/?code=a-b-c", "", "", "", nil); !strings.Contains(w.Body.String(), `value="/?code=a-b-c"`) {
		t.Fatal("page does not keep the link")
	}
	if w := do("POST", "/login", "ada", "wrong", "", nil); w.Code != 401 || len(w.Result().Cookies()) != 0 {
		t.Fatal("wrong password", w.Code)
	}
	if w := do("POST", "/login", "ada", "correct horse", "https://evil.test", nil); w.Code != 403 {
		t.Fatal("cross-site", w.Code)
	}
	w := do("POST", "/login", "ada", "correct horse", "https://site.test", nil)
	if w.Code != 303 || w.Header().Get("Location") != "/?code=a-b-c" || !w.Result().Cookies()[0].Secure {
		t.Fatal("sign-in", w.Code, w.Header())
	}
	if w := do("GET", "/check", "", "", "", w.Result().Cookies()[0]); w.Code != 204 {
		t.Fatal("signed-in check", w.Code)
	}
	for _, v := range []string{"9999999999.00", g.session(time.Now().Add(-time.Hour)), "x"} {
		if w := do("GET", "/check", "", "", "", &http.Cookie{Name: loginCookie, Value: v}); w.Code != 401 {
			t.Fatal("bad session accepted", v)
		}
	}
	for _, p := range []string{"https://evil.test/", "//evil.test", `/\evil.test`, "/login"} {
		if localPath(p) != "/" {
			t.Fatal(p)
		}
	}
}
