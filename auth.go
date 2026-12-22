package main

import (
	"bufio"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

const (
	passScheme = "pbkdf2-sha256"
	passIter   = 600000

	// failed logins (per client): number without a delay, then doubling up to the max.; forgotten after authForget
	authFree     = 3
	authMaxDelay = time.Minute
	authForget   = time.Hour
)

// PassHash is a salted password hash, in the config file as scheme$iterations$salt$hash
type PassHash struct {
	iter int
	salt []byte
	key  []byte
}

func newPassHash(pw string) (*PassHash, error) {
	h := &PassHash{ iter: passIter, salt: make([]byte, 16) }
	rand.Read(h.salt)

	var err error
	h.key, err = pbkdf2.Key(sha256.New, pw, h.salt, h.iter, sha256.Size)
	return h, err
}

func parsePassHash(s string) (*PassHash, error) {
	e := errors.New("invalid password hash, use -setpass to set a password")

	p := strings.Split(s, "$")
	if len(p) != 4 || p[0] != passScheme { return nil, e }

	iter, err := strconv.Atoi(p[1])
	if err != nil || iter < 1 { return nil, e }
	salt, err := base64.RawStdEncoding.DecodeString(p[2])
	if err != nil || len(salt) == 0 { return nil, e }
	key, err := base64.RawStdEncoding.DecodeString(p[3])
	if err != nil || len(key) != sha256.Size { return nil, e }

	return &PassHash{ iter: iter, salt: salt, key: key }, nil
}

func (h *PassHash) String() string {
	enc := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("%s$%d$%s$%s", passScheme, h.iter, enc(h.salt), enc(h.key))
}

func (h *PassHash) verify(pw string) bool {
	key, err := pbkdf2.Key(sha256.New, pw, h.salt, h.iter, len(h.key))
	return err == nil && subtle.ConstantTimeCompare(key, h.key) == 1
}

// setPassword prompts for a password and saves its hash to the config file (-setpass)
func setPassword(fp string) error {
	if fp == "" { return errors.New("no config directory, provide a config file (-c)") }

	pw, err := readPassword()
	if err != nil { return err }

	var hash *string
	if pw != "" {
		h, err := newPassHash(pw)
		if err != nil { return err }
		s := h.String()
		hash = &s
	}
	if err := updateConfig(fp, map[string]*string{ "password": hash }); err != nil { return err }

	if hash == nil {
		fmt.Println("Password removed:", fp)
	} else {
		fmt.Println("Password set:", fp)
	}
	return nil
}

func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())

	// piped
	if !term.IsTerminal(fd) {
		s, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && (err != io.EOF || s == "") { return "", fmt.Errorf("unable to read password: %w", err) }
		return strings.TrimRight(s, "\r\n"), nil
	}

	ask := func(s string) (string, error) {
		fmt.Print(s)
		b, err := term.ReadPassword(fd)
		fmt.Println()
		return string(b), err
	}
	pw, err := ask("New password or PIN (empty: remove): ")
	if err != nil || pw == "" { return "", err }
	again, err := ask("Repeat: ")
	if err != nil { return "", err }
	if pw != again { return "", errors.New("passwords don't match, nothing changed") }
	return pw, nil
}

// hostGuard only accepts requests addressed to this server by ip, a local name or one of the names given.
// Otherwise a website could point its own domain at a local address, and access the server as same-origin (dns rebinding).
func hostGuard(next http.Handler, names []string) http.Handler {
	norm := func(s string) string { return strings.ToLower(strings.TrimSuffix(s, ".")) }

	allowed := map[string]bool{}
	for _, v := range names { allowed[norm(v)] = true }
	if v, err := os.Hostname(); err == nil { allowed[norm(v)] = true }

	ok := func(host string) bool {
		if h, _, err := net.SplitHostPort(host); err == nil { host = h }
		host = norm(strings.Trim(host, "[]"))

		if allowed["*"] || allowed[host] { return true }
		if _, err := netip.ParseAddr(host); err == nil { return true }
		// not public: no dot (also: no host header), local domains
		if !strings.Contains(host, ".") { return true }
		return slices.ContainsFunc([]string{ ".localhost", ".local", ".lan", ".internal", ".home.arpa" }, func(s string) bool {
			return strings.HasSuffix(host, s)
		})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ok(r.Host) {
			http.Error(w, "Unknown host name. To allow it, add it to the -hosts option (command line or config file).", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type authFail struct {
	n     int
	last  time.Time
	until time.Time
}

// Auth requires a login for everything but the static files.
// The session is a cookie with a random token, valid until the server exits.
type Auth struct {
	next   http.Handler
	pass   *PassHash
	cookie string
	token  string

	mu    sync.Mutex
	fails map[string]authFail
}

func newAuth(next http.Handler, pass *PassHash, port uint) *Auth {
	return &Auth{
		next:   next,
		pass:   pass,
		cookie: fmt.Sprintf("thumbnailer_%d", port), // cookies are shared across ports
		token:  rand.Text(),
		fails:  map[string]authFail{},
	}
}

func (a *Auth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/static/") {
		a.next.ServeHTTP(w, r)
		return
	}
	if r.URL.Path == "/login" {
		a.login(w, r)
		return
	}
	if c, err := r.Cookie(a.cookie); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(a.token)) == 1 {
		a.next.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
		query := ""
		if r.URL.Path == "/" { query = r.URL.RawQuery }
		loginPage(w, http.StatusUnauthorized, query, "")
		return
	}
	http.Error(w, "Login required", http.StatusUnauthorized)
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 16 << 10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	query := r.PostForm.Get("query")

	ok, wait := a.check(clientKey(r.RemoteAddr), r.PostForm.Get("password"))
	if wait > 0 {
		s := int(wait.Seconds()) + 1
		w.Header().Set("Retry-After", strconv.Itoa(s))
		loginPage(w, http.StatusTooManyRequests, query, fmt.Sprintf("Too many attempts, wait %d s", s))
		return
	}
	if !ok {
		loginPage(w, http.StatusUnauthorized, query, "Wrong password")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     a.cookie,
		Value:    a.token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	to := "/"
	if v, err := url.ParseQuery(query); err == nil && len(v) > 0 { to += "?" + v.Encode() }
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// check verifies the password, unless the client has to wait after failed attempts.
// One at a time, so parallel requests don't get around the delay.
func (a *Auth) check(client, pw string) (bool, time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()

	now := time.Now()
	for k, f := range a.fails {
		if now.Sub(f.last) > authForget { delete(a.fails, k) }
	}

	f := a.fails[client]
	if wait := f.until.Sub(now); wait > 0 { return false, wait }

	if a.pass.verify(pw) {
		delete(a.fails, client)
		return true, 0
	}

	f.n++
	f.last = time.Now()
	if f.n > authFree {
		f.until = f.last.Add(min(authMaxDelay, time.Second << min(f.n-authFree, 10)))
	}
	a.fails[client] = f
	return false, 0
}

// clientKey is the client's ip; ipv6: its /64 network, as a client may use any address thereof
func clientKey(addr string) string {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil { return addr }
	ip := ap.Addr().Unmap().WithZone("")
	if ip.Is6() {
		if p, err := ip.Prefix(64); err == nil { return p.String() }
	}
	return ip.String()
}

func loginPage(w http.ResponseWriter, status int, query, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html>
<html>
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>thumbnailer</title>
<link rel="icon" type="image/x-icon" href="/static/favicon.ico">
<link rel="stylesheet" href="/static/style.css">
</head>
<body>
<script>
if ((localStorage.getItem("scheme") || (matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark")) == "light") document.body.classList.add("light");
</script>
<form class="login" method="post" action="/login">
	<input type="hidden" name="query" value="%s" />
	<input type="password" name="password" placeholder="password" aria-label="Password" autocomplete="current-password" required autofocus />
	<button type="submit">Log in</button>
	<p role="alert">%s</p>
</form>
</body>
</html>
`, html.EscapeString(query), html.EscapeString(msg))
}
