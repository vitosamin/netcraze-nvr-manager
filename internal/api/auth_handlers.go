package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/auth"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !originAllowed(r) {
		writeAPIError(w, http.StatusForbidden, "origin", "некорректный Origin")
		return
	}
	ip := clientIP(r)
	if ok, retry := s.app.Limiter.Allow(ip); !ok {
		secs := int(retry.Seconds()) + 1
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeAPIError(w, http.StatusTooManyRequests, "rate_limited", "слишком много попыток входа, попробуйте позже")
		return
	}
	var req loginRequest
	if err := decodeJSON(w, r, &req, 16<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	req.Username = strings.ToLower(strings.TrimSpace(req.Username))
	user, err := s.app.Users.Authenticate(req.Username, req.Password)
	if err != nil {
		s.app.Limiter.Fail(ip)
		s.app.Logger.Warn("вход: неудачная попытка с %s", ip)
		writeAPIError(w, http.StatusUnauthorized, "invalid_credentials", auth.ErrInvalidCredentials.Error())
		return
	}
	s.app.Limiter.Reset(ip)
	token, sess, err := s.app.Sessions.Create(user.Username)
	if err != nil {
		writeInternalError(w, s.app.Logger, err)
		return
	}
	s.setSessionCookie(w, r, token, sess.ExpiresAt)
	s.app.Logger.Info("вход: пользователь %s подключился с %s (роль %s)", user.Username, ip, user.Role)
	writeJSON(w, http.StatusOK, map[string]any{
		"user": user.Public(), "csrf_token": sess.CSRFToken, "version": s.app.Version,
		"password_change_required": user.MustChangePassword,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	token := requestToken(r)
	if token != "" {
		s.app.Sessions.Delete(token)
	}
	s.clearSessionCookie(w, r)
	s.app.Logger.Info("выход: пользователь %s", requestUser(r).Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user := requestUser(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"user": user.Public(), "csrf_token": requestCSRF(r), "version": s.app.Version,
		"now": time.Now(), "started_at": s.startedAt,
	})
}

type passwordRequest struct {
	Current string `json:"current_password"`
	New     string `json:"new_password"`
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req passwordRequest
	if err := decodeJSON(w, r, &req, 32<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	user := requestUser(r)
	if _, err := s.app.Users.Authenticate(user.Username, req.Current); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_password", "текущий пароль неверен")
		return
	}
	if err := s.app.Users.SetPassword(user.Username, req.New, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_password", err.Error())
		return
	}
	// Keep the current session, revoke all other sessions of this user.
	s.app.Sessions.DeleteUser(user.Username, requestToken(r))
	s.app.Logger.Info("пароль изменён: пользователь %s", user.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUsersList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"users": s.app.Users.List()})
}

type createUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func (s *Server) handleUsersCreate(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if err := decodeJSON(w, r, &req, 32<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	u, err := s.app.Users.Create(req.Username, req.Password, req.Role)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.app.Logger.Info("создан пользователь %s (роль %s) администратором %s", u.Username, u.Role, requestUser(r).Username)
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleUsersDelete(w http.ResponseWriter, r *http.Request) {
	username := r.PathValue("username")
	me := requestUser(r)
	if username == me.Username {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "нельзя удалить свою учётную запись")
		return
	}
	if err := s.app.Users.Delete(username); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.app.Sessions.DeleteUser(username, "")
	s.app.Logger.Info("пользователь %s удалён администратором %s", username, me.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type resetPasswordRequest struct {
	Password string `json:"password"`
}

func (s *Server) handleUsersResetPassword(w http.ResponseWriter, r *http.Request) {
	username := r.PathValue("username")
	me := requestUser(r)
	if username == me.Username {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "свой пароль меняйте в разделе настроек")
		return
	}
	var req resetPasswordRequest
	if err := decodeJSON(w, r, &req, 32<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.app.Users.SetPassword(username, req.Password, true); err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		} else {
			writeAPIError(w, http.StatusBadRequest, "bad_request", publicError(err))
		}
		return
	}
	s.app.Sessions.DeleteUser(username, "")
	s.app.Logger.Info("пароль пользователя %s сброшен администратором %s", username, me.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
