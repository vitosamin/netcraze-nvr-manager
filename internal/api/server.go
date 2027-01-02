package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/app"
	"github.com/vitosamin/netcraze-nvr-manager/internal/auth"
	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
	"github.com/vitosamin/netcraze-nvr-manager/internal/web"
)

const sessionCookie = "nvr_session"

type Server struct {
	app       *app.App
	webFS     fs.FS
	indexPage []byte
	startedAt time.Time
	handler   http.Handler

	transcodeSem chan struct{}
	exportSem    chan struct{}
}

type ctxKey string

const (
	ctxUser  ctxKey = "user"
	ctxCSRF  ctxKey = "csrf"
	ctxToken ctxKey = "token"
)

func New(a *app.App) (*Server, error) {
	ui := web.UI()
	index, err := fs.ReadFile(ui, "index.html")
	if err != nil {
		return nil, fmt.Errorf("встроенный веб-интерфейс: %w", err)
	}
	s := &Server{
		app: a, webFS: ui, indexPage: index, startedAt: time.Now(),
		transcodeSem: make(chan struct{}, 1), exportSem: make(chan struct{}, 1),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)

	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.auth(false, s.handleLogout))
	mux.HandleFunc("GET /api/auth/me", s.auth(false, s.handleMe))
	mux.HandleFunc("POST /api/auth/password", s.auth(false, s.handlePassword))

	mux.HandleFunc("GET /api/users", s.auth(true, s.handleUsersList))
	mux.HandleFunc("POST /api/users", s.auth(true, s.handleUsersCreate))
	mux.HandleFunc("DELETE /api/users/{username}", s.auth(true, s.handleUsersDelete))
	mux.HandleFunc("POST /api/users/{username}/password", s.auth(true, s.handleUsersResetPassword))

	mux.HandleFunc("GET /api/settings", s.auth(false, s.handleSettingsGet))
	mux.HandleFunc("PUT /api/settings", s.auth(true, s.handleSettingsPut))
	mux.HandleFunc("POST /api/config/backup", s.auth(true, s.handleBackup))
	mux.HandleFunc("POST /api/config/restore", s.auth(true, s.handleRestore))

	mux.HandleFunc("GET /api/cameras", s.auth(false, s.handleCamerasList))
	mux.HandleFunc("POST /api/cameras", s.auth(true, s.handleCameraCreate))
	mux.HandleFunc("POST /api/cameras/discover", s.auth(true, s.handleCameraDiscover))
	mux.HandleFunc("POST /api/cameras/test", s.auth(true, s.handleCameraTest))
	mux.HandleFunc("POST /api/onvif/probe", s.auth(true, s.handleONVIFProbe))
	mux.HandleFunc("GET /api/cameras/{id}", s.auth(false, s.handleCameraGet))
	mux.HandleFunc("PUT /api/cameras/{id}", s.auth(true, s.handleCameraUpdate))
	mux.HandleFunc("DELETE /api/cameras/{id}", s.auth(true, s.handleCameraDelete))
	mux.HandleFunc("POST /api/cameras/{id}/probe", s.auth(true, s.handleCameraProbe))
	mux.HandleFunc("POST /api/cameras/{id}/ptz", s.auth(true, s.handlePTZMove))
	mux.HandleFunc("POST /api/cameras/{id}/ptz/stop", s.auth(true, s.handlePTZStop))

	mux.HandleFunc("GET /api/archive", s.auth(false, s.handleArchiveList))
	mux.HandleFunc("GET /api/archive/segment/{id}/play", s.auth(false, s.handleSegmentPlay))
	mux.HandleFunc("GET /api/archive/segment/{id}/download", s.auth(false, s.handleSegmentDownload))
	mux.HandleFunc("POST /api/archive/export", s.auth(false, s.handleArchiveExport))

	mux.HandleFunc("GET /api/events", s.auth(false, s.handleEvents))

	mux.HandleFunc("GET /api/storage", s.auth(false, s.handleStorageGet))
	mux.HandleFunc("PUT /api/storage", s.auth(true, s.handleStoragePut))

	mux.HandleFunc("GET /api/system/status", s.auth(false, s.handleSystemStatus))
	mux.HandleFunc("GET /api/system/logs", s.auth(false, s.handleLogs))
	mux.HandleFunc("GET /api/system/diagnostics", s.auth(true, s.handleSystemDiagnostics))
	mux.HandleFunc("GET /api/system/updates", s.auth(false, s.handleUpdates))

	mux.HandleFunc("GET /live/", s.handleLive)
	mux.HandleFunc("GET /api/", s.handleAPINotFound)
	mux.HandleFunc("GET /", s.handleStatic)

	s.handler = securityHeaders(recoverMW(a.Logger, mux))
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) HTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return s.app.Config().Server.TrustProxyTLS && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", HttpOnly: true,
		Secure: s.HTTPS(r), SameSite: http.SameSiteStrictMode,
		Expires: expires, MaxAge: int(time.Until(expires).Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", HttpOnly: true,
		Secure: s.HTTPS(r), SameSite: http.SameSiteStrictMode, MaxAge: -1, Expires: time.Unix(0, 0),
	})
}

func (s *Server) auth(admin bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || cookie.Value == "" {
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "требуется вход")
			return
		}
		sess, ok := s.app.Sessions.Get(cookie.Value)
		if !ok {
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "сессия истекла, войдите снова")
			return
		}
		user, ok := s.app.Users.Get(sess.Username)
		if !ok {
			s.app.Sessions.Delete(cookie.Value)
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "пользователь удалён")
			return
		}
		if isUnsafeMethod(r.Method) {
			if !s.validCSRF(r, sess) {
				writeAPIError(w, http.StatusForbidden, "csrf", "некорректный CSRF-токен или Origin")
				return
			}
		}
		if user.MustChangePassword && !passwordChangeAllowed(r) {
			writeAPIError(w, http.StatusForbidden, "password_change_required", "сначала смените временный пароль")
			return
		}
		if admin && user.Role != "admin" {
			writeAPIError(w, http.StatusForbidden, "forbidden", "нужны права администратора")
			return
		}
		ctx := context.WithValue(r.Context(), ctxUser, user)
		ctx = context.WithValue(ctx, ctxCSRF, sess.CSRFToken)
		ctx = context.WithValue(ctx, ctxToken, cookie.Value)
		next(w, r.WithContext(ctx))
	}
}

func isUnsafeMethod(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func passwordChangeAllowed(r *http.Request) bool {
	if r.URL.Path == "/api/auth/password" && r.Method == http.MethodPost {
		return true
	}
	if r.URL.Path == "/api/auth/logout" && r.Method == http.MethodPost {
		return true
	}
	if r.URL.Path == "/api/auth/me" && r.Method == http.MethodGet {
		return true
	}
	return false
}

func requestUser(r *http.Request) auth.User {
	u, _ := r.Context().Value(ctxUser).(auth.User)
	return u
}

func requestCSRF(r *http.Request) string {
	v, _ := r.Context().Value(ctxCSRF).(string)
	return v
}

func requestToken(r *http.Request) string {
	v, _ := r.Context().Value(ctxToken).(string)
	return v
}

func (s *Server) validCSRF(r *http.Request, sess auth.Session) bool {
	token := r.Header.Get("X-CSRF-Token")
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(sess.CSRFToken)) != 1 {
		return false
	}
	return originAllowed(r)
}

func originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type apiError struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

func writeAPIError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, apiError{Error: msg, Code: code})
}

func publicError(err error) string {
	if err == nil {
		return ""
	}
	msg := logx.Redact(err.Error())
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return msg
}

func writeInternalError(w http.ResponseWriter, log *logx.Logger, err error) {
	if log != nil {
		log.Error("%s", publicError(err))
	}
	writeAPIError(w, http.StatusInternalServerError, "internal", "внутренняя ошибка сервера")
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	ct := r.Header.Get("Content-Type")
	if ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return errors.New("ожидается Content-Type application/json")
	}
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return errors.New("слишком большой запрос")
		}
		if errors.Is(err, io.EOF) {
			return errors.New("пустое тело запроса")
		}
		return fmt.Errorf("некорректный JSON: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("в JSON есть лишние данные")
	}
	return nil
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	writeAPIError(w, http.StatusNotFound, "not_found", "метод API не найден")
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	p := path.Clean("/" + r.URL.Path)
	if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/live/") {
		http.NotFound(w, r)
		return
	}
	if p != "/" {
		rel := strings.TrimPrefix(p, "/")
		if data, err := fs.ReadFile(s.webFS, rel); err == nil {
			s.serveStatic(w, r, rel, data)
			return
		}
		if strings.HasPrefix(p, "/assets/") || strings.Contains(path.Base(p), ".") {
			http.NotFound(w, r)
			return
		}
	}
	// Client-side routes (/cameras, /archive, ...) all serve the SPA shell.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(s.indexPage)
	}
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request, name string, data []byte) {
	ext := strings.ToLower(path.Ext(name))
	ct := mime.TypeByExtension(ext)
	switch ext {
	case ".js":
		ct = "text/javascript; charset=utf-8"
	case ".css":
		ct = "text/css; charset=utf-8"
	case ".svg":
		ct = "image/svg+xml"
	case ".html":
		ct = "text/html; charset=utf-8"
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	if strings.HasPrefix(name, "vendor/") || strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; media-src 'self' blob:; connect-src 'self' ws: wss:; font-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func recoverMW(log *logx.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if log != nil {
					log.Error("panic в HTTP-обработчике %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				}
				writeAPIError(w, http.StatusInternalServerError, "internal", "внутренняя ошибка")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
