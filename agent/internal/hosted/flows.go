package hosted

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/zyno-io/v8s/agent/internal/hosted/oidc"
)

// safeReturn accepts only same-site absolute paths ("/x"), never "//host" or "/\host".
func safeReturn(p string) string {
	if p == "" || p[0] != '/' || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n") {
		return "/"
	}
	if u, err := url.Parse(p); err != nil || u.IsAbs() || u.Host != "" {
		return "/"
	}
	return p
}

func (s *Server) dropFlowLocked(state string, f *flow) {
	delete(s.flows, state)
	if s.byBind[f.bind] == state {
		delete(s.byBind, f.bind)
	}
}

// putFlow stores a pending flow. A browser has at most one pending flow (a new one replaces its old one), and at
// the global cap the oldest pending flow is evicted instead of refusing, so anonymous /auth/login requests cannot
// lock real users out.
func (s *Server) putFlow(state string, f *flow) {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	if old, ok := s.byBind[f.bind]; ok {
		if of := s.flows[old]; of != nil {
			s.dropFlowLocked(old, of)
		}
	}
	if len(s.flows) >= maxFlows {
		var oldest string
		var oldestExp time.Time
		for k, of := range s.flows {
			if oldest == "" || of.exp.Before(oldestExp) {
				oldest, oldestExp = k, of.exp
			}
		}
		if of := s.flows[oldest]; of != nil {
			s.dropFlowLocked(oldest, of)
		}
	}
	f.exp = s.clock.Now().Add(flowTTL)
	s.flows[state] = f
	s.byBind[f.bind] = state
}

// takeFlow removes and returns a pending flow (single use).
func (s *Server) takeFlow(state string) *flow {
	if state == "" {
		return nil
	}
	s.fmu.Lock()
	defer s.fmu.Unlock()
	f := s.flows[state]
	if f == nil {
		return nil
	}
	s.dropFlowLocked(state, f)
	if s.clock.Now().After(f.exp) {
		return nil
	}
	return f
}

func (s *Server) setFlowCookie(w http.ResponseWriter, bind string) {
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: bind, Path: "/", MaxAge: int(flowTTL.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func (s *Server) clearFlowCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func bindOK(r *http.Request, f *flow) bool {
	c, err := r.Cookie(flowCookie)
	return err == nil && c.Value != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(f.bind)) == 1
}

// fail ends a flow with a short HTML page that explains what went wrong and offers a button to sign in again
// (to ret, when the flow got far enough to know it). It does not redirect on its own: the IdP's single sign-on
// session would bounce the browser straight back, and a cause that repeats (blocked cookies) would loop.
func (s *Server) fail(w http.ResponseWriter, code int, title, msg, ret string) {
	s.clearFlowCookie(w)
	login := "/auth/login"
	if r := safeReturn(ret); r != "/" {
		login += "?return=" + url.QueryEscape(r)
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src "+failStyleHash)
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`<!doctype html><html lang="en"><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width,initial-scale=1"><title>` + html.EscapeString(title) +
		` · v8s</title><style>` + failStyle + `</style><main><h1>` + html.EscapeString(title) + `</h1><p>` +
		html.EscapeString(msg) + `</p><a href="` + html.EscapeString(login) + `">Sign in again</a></main></html>`))
}

// failStyle uses the UI's tokens (packages/ui/src/styles/tokens.scss); the page cannot load the UI's stylesheet.
const failStyle = `:root{color-scheme:light dark;--bg:#f6f7f9;--surface:#fff;--border:#e3e5ea;--text:#15171c;` +
	`--text2:#4f5562;--accent:#4f46e5}@media (prefers-color-scheme:dark){:root{--bg:#0c0d10;--surface:#131418;` +
	`--border:#24272e;--text:#ececf0;--text2:#aeb2bd;--accent:#5b52f0}}body{margin:0;min-height:100vh;display:grid;` +
	`place-items:center;font:14px/1.5 Inter,system-ui,sans-serif;background:var(--bg);color:var(--text)}` +
	`main{box-sizing:border-box;max-width:min(26rem,100vw - 32px);margin:16px;padding:24px;border:1px solid var(--border);` +
	`border-radius:12px;background:var(--surface)}h1{margin:0 0 6px;font-size:18px;font-weight:600}` +
	`p{margin:0 0 20px;color:var(--text2)}a{display:inline-flex;align-items:center;height:32px;padding:0 14px;` +
	`border-radius:8px;background:var(--accent);color:#fff;text-decoration:none;font-weight:600}` +
	`a:focus-visible{outline:2px solid var(--accent);outline-offset:2px}`

var failStyleHash = func() string {
	sum := sha256.Sum256([]byte(failStyle))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// startFlow redirects the browser to the provider for the login or cluster app.
func (s *Server) startFlow(w http.ResponseWriter, r *http.Request, p *oidc.Provider, f *flow, prompt string) {
	verifier, challenge := oidc.PKCE()
	state := oidc.Random(24)
	f.verifier, f.nonce, f.interactive = verifier, oidc.Random(16), prompt != "none"
	s.putFlow(state, f)
	u, err := p.AuthURL(r.Context(), oidc.AuthParams{State: state, Nonce: f.nonce, Challenge: challenge, Prompt: prompt})
	if err != nil {
		s.log.Error("identity provider unavailable", "err", err)
		s.fail(w, http.StatusBadGateway, "Sign-in unavailable", "The identity provider could not be reached. Try again in a moment.", f.ret)
		return
	}
	http.Redirect(w, r, u, http.StatusFound)
}

// handleLogin: GET /auth/login?return=/path starts the OIDC login (code + PKCE + state + nonce).
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		text(w, http.StatusMethodNotAllowed, "GET only\n")
		return
	}
	bind := oidc.Random(16)
	s.setFlowCookie(w, bind)
	s.startFlow(w, r, s.login, &flow{kind: flowLogin, bind: bind, ret: safeReturn(r.URL.Query().Get("return"))}, "")
}

// expiredMsg covers every flow that cannot be matched: it timed out (flowTTL), was already used (back button,
// a reload), was replaced by a newer sign-in in the same browser, or its cookie did not come back.
const expiredMsg = "This sign-in took too long or was already used. Start a new one to continue."

// handleCallback: GET /auth/callback finishes the login, creates the session, then starts the cluster flow.
func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := s.takeFlow(q.Get("state"))
	if f == nil || f.kind != flowLogin || !bindOK(r, f) {
		s.fail(w, http.StatusBadRequest, "Sign-in expired", expiredMsg, "")
		return
	}
	if e := q.Get("error"); e != "" || q.Get("code") == "" {
		s.fail(w, http.StatusUnauthorized, "Sign-in not completed", "The identity provider did not complete the sign-in.", f.ret)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	tok, err := s.login.Exchange(ctx, q.Get("code"), f.verifier, f.nonce)
	if err != nil {
		s.log.Warn("login rejected", "reason", err.Error())
		s.fail(w, http.StatusUnauthorized, "Sign-in failed", "The identity provider's response could not be verified.", f.ret)
		return
	}
	c := tok.Claims
	username := usernameOf(c, s.cfg.OIDC.UsernameClaim)
	groups := c.Strings(s.cfg.OIDC.GroupsClaim)
	if groups == nil {
		groups = []string{}
	}
	sess := s.store.Create(Identity{Sub: c.Subject, OID: c.String("oid"), Username: username, Groups: groups})
	s.setSessionCookie(w, sess)
	s.log.Info("login", "user", username)
	switch {
	case s.sameApp:
		sess.SetClusterTokens(tok.IDToken, tok.RefreshToken, c.Expiry)
		s.finish(w, f.ret)
	case s.cluster != nil:
		s.startFlow(w, r, s.cluster, &flow{kind: flowCluster, bind: f.bind, session: sess.id, ret: f.ret}, "none")
	default:
		s.finish(w, f.ret)
	}
}

// handleClusterLogin: GET /auth/cluster-login (with a session) re-runs only the cluster app flow, for
// "auth-required" clusters; silent first, interactive when the provider needs the user.
func (s *Server) handleClusterLogin(w http.ResponseWriter, r *http.Request) {
	sess := s.sessionOf(r)
	if sess == nil || s.cluster == nil || s.sameApp {
		http.Redirect(w, r, "/auth/login?return="+url.QueryEscape(safeReturn(r.URL.Query().Get("return"))), http.StatusFound)
		return
	}
	bind := oidc.Random(16)
	s.setFlowCookie(w, bind)
	s.startFlow(w, r, s.cluster, &flow{kind: flowCluster, bind: bind, session: sess.id, ret: safeReturn(r.URL.Query().Get("return"))}, "none")
}

// handleClusterCallback finishes the cluster app flow and stores the ID and refresh tokens in the session.
func (s *Server) handleClusterCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := s.takeFlow(q.Get("state"))
	if f == nil || f.kind != flowCluster || !bindOK(r, f) {
		s.fail(w, http.StatusBadRequest, "Sign-in expired", expiredMsg, "")
		return
	}
	sess, ok := s.store.Lookup(f.session)
	if !ok {
		s.fail(w, http.StatusUnauthorized, "Session ended", "Your v8s session ended while you were signing in.", f.ret)
		return
	}
	if e := q.Get("error"); e != "" {
		switch e {
		case "login_required", "interaction_required", "consent_required", "account_selection_required":
			if !f.interactive { // silent attempt failed: fall back to the interactive flow, once
				s.startFlow(w, r, s.cluster, &flow{kind: flowCluster, bind: f.bind, session: f.session, ret: f.ret}, "")
				return
			}
		}
		s.log.Warn("cluster sign-in not completed", "user", sess.Identity.Username, "error", e)
		sess.MarkAuthRequired()
		s.finish(w, f.ret)
		return
	}
	if q.Get("code") == "" {
		s.fail(w, http.StatusBadRequest, "Sign-in failed", "The identity provider sent an incomplete response.", f.ret)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	tok, err := s.cluster.Exchange(ctx, q.Get("code"), f.verifier, f.nonce)
	if err != nil || !sameUser(sess.Identity, tok.Claims, s.cfg.OIDC.UsernameClaim) {
		reason := "different user"
		if err != nil {
			reason = err.Error()
		}
		s.log.Warn("cluster token rejected", "user", sess.Identity.Username, "reason", reason)
		sess.MarkAuthRequired()
		s.finish(w, f.ret)
		return
	}
	sess.SetClusterTokens(tok.IDToken, tok.RefreshToken, tok.Claims.Expiry)
	s.finish(w, f.ret)
}

// usernameOf maps the ID token to the user name: the configured claim, else a verified email, else the subject.
// Like Kubernetes' own OIDC authenticator, an email the IdP says is unverified is not an identity. Pick a claim
// that is unique and not user-editable at your IdP (docs/auth.md): it becomes the impersonated user name.
func usernameOf(c *oidc.Claims, claim string) string {
	if u := c.String(claim); u != "" {
		return u
	}
	if v, ok := c.Raw["email_verified"].(bool); !ok || v {
		if e := c.String("email"); e != "" {
			return e
		}
	}
	return c.Subject
}

// sameUser checks that the cluster app's token is for the person who logged in. Entra's sub differs per app
// registration, so the provider-wide oid and the username claim count too.
func sameUser(id Identity, c *oidc.Claims, usernameClaim string) bool {
	if c.Subject != "" && c.Subject == id.Sub {
		return true
	}
	if oid := c.String("oid"); oid != "" && oid == id.OID {
		return true
	}
	u := c.String(usernameClaim)
	if u == "" {
		u = c.String("email")
	}
	return u != "" && u == id.Username
}

// finish ends a flow: the flow cookie goes, and the browser continues to the app by a client-side navigation
// (an HTML page, not a 302), because a redirect chain that began at the provider is cross-site and would not
// carry the SameSite=Strict session cookie to the app's first request.
func (s *Server) finish(w http.ResponseWriter, ret string) {
	s.clearFlowCookie(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	e := html.EscapeString(safeReturn(ret))
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=` + e +
		`"><title>Signed in</title><p>Signed in. <a href="` + e + `">Continue</a></p>`))
}
