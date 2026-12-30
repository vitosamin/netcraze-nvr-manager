package api

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
)

// handleLive authenticates and proxies exactly two go2rtc endpoints:
//
//	GET /live/api/ws?src=<camera-id>          (MSE / WebRTC signaling)
//	GET /live/api/frame.jpeg?src=<camera-id>  (snapshot)
//
// go2rtc's API is never exposed directly. In particular /api/streams,
// /api/config, /api/exit and ad-hoc sources are unreachable.
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method", "только GET")
		return
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "требуется вход")
		return
	}
	sess, ok := s.app.Sessions.Get(cookie.Value)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "сессия истекла")
		return
	}
	user, ok := s.app.Users.Get(sess.Username)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "пользователь удалён")
		return
	}
	if user.MustChangePassword {
		writeAPIError(w, http.StatusForbidden, "password_change_required", "сначала смените временный пароль")
		return
	}
	if !originAllowed(r) {
		writeAPIError(w, http.StatusForbidden, "origin", "некорректный Origin")
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/live")
	switch p {
	case "/api/ws", "/api/frame.jpeg":
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "недопустимый путь live")
		return
	}
	src := r.URL.Query()["src"]
	if len(src) != 1 {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "нужен ровно один параметр src")
		return
	}
	if !s.app.Live.SourceNames()[src[0]] {
		writeAPIError(w, http.StatusNotFound, "not_found", "источник не найден")
		return
	}
	// Reject any unusual query keys so the source list cannot be extended by
	// go2rtc-specific parameters.
	for key := range r.URL.Query() {
		if key != "src" && key != "_" {
			writeAPIError(w, http.StatusBadRequest, "bad_request", "недопустимый параметр запроса")
			return
		}
	}
	upstream, ready := s.app.Live.Upstream()
	if !ready {
		if p == "/api/frame.jpeg" {
			// Snapshot requests are used by background dashboard refreshes and
			// camera thumbnails. A 204 avoids broken-image noise while go2rtc is
			// restarting after a camera edit; the UI retries by itself.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeAPIError(w, http.StatusServiceUnavailable, "live_unavailable", "live-просмотр сейчас недоступен")
		return
	}
	target, err := url.Parse("http://" + upstream)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, "live_error", "некорректный upstream")
		return
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Director = func(req *http.Request) {
		req.URL.Scheme = target.Scheme
		req.URL.Host = target.Host
		req.URL.Path = p
		req.URL.RawPath = ""
		req.Host = target.Host
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		req.Header.Del("X-CSRF-Token")
		req.Header.Del("Origin")
		req.Header.Del("Referer")
	}
	proxy.ModifyResponse = func(resp *http.Response) error {
		resp.Header.Del("Access-Control-Allow-Origin")
		resp.Header.Del("Access-Control-Allow-Methods")
		resp.Header.Del("Access-Control-Allow-Headers")
		resp.Header.Del("Server")
		return nil
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		s.app.Logger.Warn("live proxy: %s", logx.Redact(err.Error()))
		if p == "/api/frame.jpeg" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeAPIError(w, http.StatusBadGateway, "live_error", "go2rtc не ответил")
	}
	proxy.ServeHTTP(w, r)
}
