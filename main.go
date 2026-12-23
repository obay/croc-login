// croc-login is the sign-in page in front of croc-web. nginx asks it about every
// request (auth_request /check) and sends signed-out visitors to its page; file
// data never passes through it.
// Environment: LISTEN, LOGIN_USER, LOGIN_PASSWORD_FILE.
// "croc-login setup" writes the services and the nginx site; see setup.go.
package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	loginCookie      = "croc_session"
	loginPath        = "/login"
	loginLifetime    = 12 * time.Hour
	loginFailDelay   = time.Second
	maxLoginFailures = 4
	maxLoginBody     = 8 << 10
)

//go:embed login.html
var loginHTML string

var loginPage = template.Must(template.New("login").Parse(loginHTML))

// loginGate signs sessions with a key created at startup, so a restart signs
// everyone out and nothing has to be stored.
type loginGate struct {
	user     [sha256.Size]byte
	password [sha256.Size]byte
	key      []byte
	failures chan struct{}
}

func newLoginGate(user, password string) (*loginGate, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return &loginGate{
		user:     sha256.Sum256([]byte(user)),
		password: sha256.Sum256([]byte(password)),
		key:      key,
		failures: make(chan struct{}, maxLoginFailures),
	}, nil
}

func (g *loginGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/check":
		if g.signedIn(r) {
			w.WriteHeader(http.StatusNoContent)
		} else {
			w.WriteHeader(http.StatusUnauthorized)
		}
	case r.URL.Path == loginPath && r.Method == http.MethodPost:
		g.login(w, r)
	case r.URL.Path == loginPath && g.signedIn(r):
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html"):
		g.show(w, localPath(r.URL.RequestURI()), "", http.StatusOK)
	default:
		http.Error(w, "sign in first", http.StatusUnauthorized)
	}
}

func (g *loginGate) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-site sign-in is not allowed", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid sign-in form", http.StatusBadRequest)
		return
	}
	next := localPath(r.PostForm.Get("next"))
	user := sha256.Sum256([]byte(strings.TrimSpace(r.PostForm.Get("username"))))
	password := sha256.Sum256([]byte(r.PostForm.Get("password")))
	if subtle.ConstantTimeCompare(user[:], g.user[:])&subtle.ConstantTimeCompare(password[:], g.password[:]) != 1 {
		// Slow guessing down without letting it tie up many requests.
		select {
		case g.failures <- struct{}{}:
			time.Sleep(loginFailDelay)
			<-g.failures
			log.Print("sign-in failed")
			g.show(w, next, "That username or password is not right.", http.StatusUnauthorized)
		default:
			g.show(w, next, "Too many attempts. Wait a moment and try again.", http.StatusTooManyRequests)
		}
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     loginCookie,
		Value:    g.session(time.Now().Add(loginLifetime)),
		Path:     "/",
		MaxAge:   int(loginLifetime.Seconds()),
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (g *loginGate) show(w http.ResponseWriter, next, problem string, status int) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		http.Error(w, "could not create the sign-in page", http.StatusInternalServerError)
		return
	}
	nonce := hex.EncodeToString(random)
	header := w.Header()
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Referrer-Policy", "same-origin")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+
		"'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = loginPage.Execute(w, struct{ Nonce, Next, Error string }{nonce, next, problem})
}

func (g *loginGate) sign(expires string) string {
	mac := hmac.New(sha256.New, g.key)
	mac.Write([]byte(expires))
	return hex.EncodeToString(mac.Sum(nil))
}

func (g *loginGate) session(expires time.Time) string {
	value := strconv.FormatInt(expires.Unix(), 10)
	return value + "." + g.sign(value)
}

func (g *loginGate) signedIn(r *http.Request) bool {
	cookie, err := r.Cookie(loginCookie)
	if err != nil {
		return false
	}
	expires, signature, found := strings.Cut(cookie.Value, ".")
	if !found || !hmac.Equal([]byte(signature), []byte(g.sign(expires))) {
		return false
	}
	seconds, err := strconv.ParseInt(expires, 10, 64)
	return err == nil && time.Now().Unix() < seconds
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	return err == nil && strings.EqualFold(parsed.Host, r.Host)
}

// localPath returns target when it is a path on this site, and "/" otherwise.
func localPath(target string) string {
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" ||
		!strings.HasPrefix(parsed.Path, "/") || strings.HasPrefix(parsed.Path, "//") ||
		strings.Contains(target, `\`) || parsed.Path == loginPath {
		return "/"
	}
	return parsed.RequestURI()
}

const usage = `croc-login is the sign-in page in front of croc-web.

  croc-login           run the sign-in page (needs LISTEN, LOGIN_USER, LOGIN_PASSWORD_FILE)
  croc-login setup     set up the services and the nginx site on this server; see setup --help

`

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "setup":
			if err := runSetup(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "croc-login setup:", err)
				os.Exit(1)
			}
		case "help", "-h", "--help":
			fmt.Print(usage)
		default:
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
		return
	}
	serve()
}

func serve() {
	password, err := os.ReadFile(os.Getenv("LOGIN_PASSWORD_FILE"))
	if err != nil {
		log.Fatal(err)
	}
	user, secret := os.Getenv("LOGIN_USER"), strings.TrimSpace(string(password))
	if user == "" || len(secret) < minPassword {
		log.Fatalf("LOGIN_USER and a password of at least %d characters are required", minPassword)
	}
	gate, err := newLoginGate(user, secret)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: os.Getenv("LISTEN"), Handler: gate, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10}
	log.Print("ready on ", server.Addr)
	log.Fatal(server.ListenAndServe())
}
