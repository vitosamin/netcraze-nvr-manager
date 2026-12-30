package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/app"
	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/onvif"
	"github.com/vitosamin/netcraze-nvr-manager/internal/probe"
	"github.com/vitosamin/netcraze-nvr-manager/internal/recorder"
)

type onvifView struct {
	Host        string               `json:"host"`
	Port        int                  `json:"port"`
	Username    string               `json:"username"`
	DeviceXAddr string               `json:"device_xaddr"`
	Profiles    []config.ProfileInfo `json:"profiles"`
	MainProfile string               `json:"main_profile"`
	SubProfile  string               `json:"sub_profile"`
	HasPTZ      bool                 `json:"has_ptz"`
	HasEvents   bool                 `json:"has_events"`
	HasPassword bool                 `json:"has_password"`
}

type cameraView struct {
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	Enabled       bool                    `json:"enabled"`
	Source        string                  `json:"source"`
	RecordMode    string                  `json:"record_mode"`
	Schedule      []config.ScheduleWindow `json:"schedule"`
	RetentionDays int                     `json:"retention_days"`
	MotionPreSec  int                     `json:"motion_pre_sec"`
	MotionPostSec int                     `json:"motion_post_sec"`
	LiveStream    string                  `json:"live_stream"`
	MainURLMasked string                  `json:"main_url_masked,omitempty"`
	SubURLMasked  string                  `json:"sub_url_masked,omitempty"`
	HasMainURL    bool                    `json:"has_main_url"`
	HasSubURL     bool                    `json:"has_sub_url"`
	ONVIF         *onvifView              `json:"onvif,omitempty"`
	Runtime       app.RuntimeInfo         `json:"runtime"`
	Recorder      *recorder.Status        `json:"recorder"`
	Online        bool                    `json:"online"`
	CreatedAt     time.Time               `json:"created_at"`
	UpdatedAt     time.Time               `json:"updated_at"`
}

func (s *Server) cameraView(cam config.Camera, rec *recorder.Status) cameraView {
	v := cameraView{
		ID: cam.ID, Name: cam.Name, Enabled: cam.Enabled, Source: cam.Source,
		RecordMode: cam.RecordMode, Schedule: cam.Schedule, RetentionDays: cam.RetentionDays,
		MotionPreSec: cam.MotionPreSec, MotionPostSec: cam.MotionPostSec, LiveStream: cam.LiveStream,
		HasMainURL: cam.MainURL != "", HasSubURL: cam.SubURL != "",
		Runtime: s.app.Runtime(cam.ID), Recorder: rec, CreatedAt: cam.CreatedAt, UpdatedAt: cam.UpdatedAt,
	}
	if v.Schedule == nil {
		v.Schedule = []config.ScheduleWindow{}
	}
	if cam.MainURL != "" {
		v.MainURLMasked = config.MaskURL(cam.MainURL)
	}
	if cam.SubURL != "" {
		v.SubURLMasked = config.MaskURL(cam.SubURL)
	}
	if cam.ONVIF != nil {
		v.ONVIF = &onvifView{
			Host: cam.ONVIF.Host, Port: cam.ONVIF.Port, Username: cam.ONVIF.Username,
			DeviceXAddr: cam.ONVIF.DeviceXAddr, Profiles: cam.ONVIF.Profiles,
			MainProfile: cam.ONVIF.MainProfile, SubProfile: cam.ONVIF.SubProfile,
			HasPTZ: cam.ONVIF.HasPTZ, HasEvents: cam.ONVIF.HasEvents,
			HasPassword: cam.ONVIF.Password != "",
		}
	}
	probeTTL := time.Duration(s.app.Config().Recording.ProbeSeconds*2+90) * time.Second
	v.Online = cameraOnline(cam.Enabled, v.Runtime, rec, probeTTL, time.Now())
	return v
}

// cameraOnline prefers an active recorder over a probe result: a successful
// recording proves the camera is reachable, while a failed periodic probe may
// simply mean the camera rejects an extra RTSP connection.
func cameraOnline(enabled bool, rt app.RuntimeInfo, rec *recorder.Status, probeTTL time.Duration, now time.Time) bool {
	if !enabled {
		return false
	}
	if rec != nil && rec.State == recorder.StateRecording {
		return true
	}
	if !rt.ProbeAt.IsZero() && now.Sub(rt.ProbeAt) < probeTTL {
		return rt.ProbeError == ""
	}
	return rt.EventState == app.EventStateSubscribed
}

func (s *Server) cameraViews() []cameraView {
	recs := map[string]recorder.Status{}
	for _, st := range s.app.Recorder.Status() {
		st := st
		recs[st.CameraID] = st
	}
	cams := s.app.Cameras()
	out := make([]cameraView, 0, len(cams))
	for _, cam := range cams {
		var rp *recorder.Status
		if r, ok := recs[cam.ID]; ok {
			r := r
			rp = &r
		}
		out = append(out, s.cameraView(cam, rp))
	}
	return out
}

func (s *Server) handleCamerasList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"cameras": s.cameraViews()})
}

func (s *Server) handleCameraGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cam, ok := s.app.Camera(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "камера не найдена")
		return
	}
	var rp *recorder.Status
	for _, st := range s.app.Recorder.Status() {
		if st.CameraID == id {
			st := st
			rp = &st
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"camera": s.cameraView(cam, rp)})
}

type onvifInput struct {
	DeviceXAddr string  `json:"device_xaddr"`
	Host        string  `json:"host"`
	Port        int     `json:"port"`
	Username    string  `json:"username"`
	Password    *string `json:"password"`
	MainProfile string  `json:"main_profile"`
	SubProfile  string  `json:"sub_profile"`
}

type onvifProbeInput struct {
	DeviceXAddr string `json:"device_xaddr"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
}

type createCameraInput struct {
	Name          string                  `json:"name"`
	Enabled       *bool                   `json:"enabled"`
	Source        string                  `json:"source"`
	RecordMode    string                  `json:"record_mode"`
	Schedule      []config.ScheduleWindow `json:"schedule"`
	RetentionDays int                     `json:"retention_days"`
	MotionPreSec  int                     `json:"motion_pre_sec"`
	MotionPostSec int                     `json:"motion_post_sec"`
	LiveStream    string                  `json:"live_stream"`
	MainURL       string                  `json:"main_url"`
	SubURL        string                  `json:"sub_url"`
	ONVIF         *onvifInput             `json:"onvif"`
}

func chooseONVIFDeviceURL(deviceXAddr, host string, port int) (string, string, int, error) {
	deviceXAddr = strings.TrimSpace(deviceXAddr)
	host = strings.TrimSpace(host)
	if deviceXAddr != "" {
		if !onvif.ValidDeviceURL(deviceXAddr) {
			return "", "", 0, errors.New("некорректный адрес ONVIF-сервиса")
		}
		u, _ := url.Parse(deviceXAddr)
		if host == "" {
			host = u.Hostname()
		}
		if port == 0 {
			if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 {
				port = p
			} else if u.Scheme == "https" {
				port = 443
			} else {
				port = 80
			}
		}
		return deviceXAddr, host, port, nil
	}
	if host == "" {
		return "", "", 0, errors.New("не задан адрес камеры ONVIF")
	}
	if port == 0 {
		port = 80
	}
	deviceURL := onvif.DeviceURL(host, port)
	if !onvif.ValidDeviceURL(deviceURL) {
		return "", "", 0, errors.New("некорректный адрес камеры ONVIF")
	}
	return deviceURL, host, port, nil
}

type onvifProbeResponse struct {
	DeviceXAddr string               `json:"device_xaddr"`
	Device      onvif.DeviceInfo     `json:"device"`
	Profiles    []config.ProfileInfo `json:"profiles"`
	HasPTZ      bool                 `json:"has_ptz"`
	HasEvents   bool                 `json:"has_events"`
	MediaXAddr  string               `json:"media_xaddr,omitempty"`
	EventsXAddr string               `json:"events_xaddr,omitempty"`
	PTZXAddr    string               `json:"ptz_xaddr,omitempty"`
}

func onvifProbeResponseFrom(deviceURL string, res *onvif.Resolved) onvifProbeResponse {
	return onvifProbeResponse{
		DeviceXAddr: deviceURL, Device: res.Device, Profiles: res.Profiles,
		HasPTZ: res.Capabilities.HasPTZ, HasEvents: res.Capabilities.HasEvents,
		MediaXAddr: res.Capabilities.MediaXAddr, EventsXAddr: res.Capabilities.EventsXAddr,
		PTZXAddr: res.Capabilities.PTZXAddr,
	}
}

func (s *Server) probeONVIF(ctx context.Context, in onvifProbeInput) (onvifProbeResponse, error) {
	deviceURL, _, _, err := chooseONVIFDeviceURL(in.DeviceXAddr, in.Host, in.Port)
	if err != nil {
		return onvifProbeResponse{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := onvif.Connect(cctx, deviceURL, strings.TrimSpace(in.Username), in.Password)
	if err != nil {
		return onvifProbeResponse{}, err
	}
	return onvifProbeResponseFrom(deviceURL, res), nil
}

func (s *Server) handleONVIFProbe(w http.ResponseWriter, r *http.Request) {
	var in onvifProbeInput
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	resp, err := s.probeONVIF(r.Context(), in)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, "onvif_error", publicError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": resp})
}

// buildONVIF connects to a camera, validates selected profiles and resolves
// RTSP URLs. On update, existing holds the previous configuration and
// passwordChanged tells whether a non-nil password was supplied by the client.
func buildONVIF(ctx context.Context, existing *config.ONVIFConfig, in onvifInput) (*config.ONVIFConfig, string, string, error) {
	password := ""
	if in.Password != nil {
		password = *in.Password
	}
	if existing != nil && in.Password == nil {
		password = existing.Password
	}
	deviceX := strings.TrimSpace(in.DeviceXAddr)
	host := strings.TrimSpace(in.Host)
	port := in.Port
	if existing != nil {
		if host == "" {
			host = existing.Host
		}
		if port == 0 {
			port = existing.Port
		}
	}
	if existing != nil && deviceX == "" && host == existing.Host && (port == 0 || port == existing.Port) && existing.DeviceXAddr != "" {
		deviceX = existing.DeviceXAddr
	}
	deviceURL, host, port, err := chooseONVIFDeviceURL(deviceX, host, port)
	if err != nil {
		return nil, "", "", err
	}
	connChanged := existing == nil || existing.Host != host || existing.Port != port ||
		existing.Username != strings.TrimSpace(in.Username) || existing.Password != password ||
		existing.DeviceXAddr != deviceURL
	var node config.ONVIFConfig
	if existing != nil {
		node = *existing
	}
	if connChanged || len(node.Profiles) == 0 {
		cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		res, err := onvif.Connect(cctx, deviceURL, strings.TrimSpace(in.Username), password)
		cancel()
		if err != nil {
			return nil, "", "", err
		}
		node = config.ONVIFConfig{
			Host: host, Port: port, Username: strings.TrimSpace(in.Username), Password: password,
			DeviceXAddr: deviceURL, MediaXAddr: res.Capabilities.MediaXAddr,
			PTZXAddr: res.Capabilities.PTZXAddr, EventsXAddr: res.Capabilities.EventsXAddr,
			Profiles: res.Profiles, HasPTZ: res.Capabilities.HasPTZ, HasEvents: res.Capabilities.HasEvents,
		}
	}
	if strings.TrimSpace(in.MainProfile) == "" {
		return nil, "", "", errors.New("не выбран основной профиль ONVIF")
	}
	if !profileExists(node.Profiles, in.MainProfile) {
		return nil, "", "", errors.New("выбранный основной профиль не найден на камере")
	}
	if in.SubProfile != "" && !profileExists(node.Profiles, in.SubProfile) {
		return nil, "", "", errors.New("выбранный дополнительный профиль не найден на камере")
	}
	node.MainProfile = in.MainProfile
	node.SubProfile = in.SubProfile
	// Stream URIs are resolved with the (possibly new) credentials.
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	client := onvif.NewClient(deviceURL, node.Username, node.Password)
	mainURL, err := client.GetStreamURI(cctx, node.MediaXAddr, node.MainProfile)
	if err != nil {
		cancel()
		return nil, "", "", err
	}
	subURL := ""
	if node.SubProfile != "" {
		subURL, err = client.GetStreamURI(cctx, node.MediaXAddr, node.SubProfile)
		if err != nil {
			cancel()
			return nil, "", "", err
		}
	}
	cancel()
	return &node, mainURL, subURL, nil
}

func profileExists(profiles []config.ProfileInfo, token string) bool {
	for _, p := range profiles {
		if p.Token == token {
			return true
		}
	}
	return false
}

func newCameraID() (string, error) {
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "cam-" + hex.EncodeToString(b), nil
}

func validateMotionMode(cam config.Camera) error {
	if cam.RecordMode == config.RecordMotion {
		if cam.Source != config.SourceONVIF || cam.ONVIF == nil || !cam.ONVIF.HasEvents {
			return errors.New("запись по движению требует ONVIF-событий; камера их не поддерживает или источник RTSP")
		}
	}
	return nil
}

func (s *Server) handleCameraCreate(w http.ResponseWriter, r *http.Request) {
	var in createCameraInput
	if err := decodeJSON(w, r, &in, 64<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now()
	cam := config.Camera{
		Name: strings.TrimSpace(in.Name), Enabled: enabled, Source: in.Source,
		RecordMode: in.RecordMode, Schedule: in.Schedule, RetentionDays: in.RetentionDays,
		MotionPreSec: in.MotionPreSec, MotionPostSec: in.MotionPostSec, LiveStream: in.LiveStream,
		CreatedAt: now, UpdatedAt: now,
	}
	id, err := newCameraID()
	if err != nil {
		writeInternalError(w, s.app.Logger, err)
		return
	}
	cam.ID = id
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	switch in.Source {
	case config.SourceONVIF:
		if in.ONVIF == nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", "не заданы параметры ONVIF")
			return
		}
		node, mainURL, subURL, err := buildONVIF(ctx, nil, *in.ONVIF)
		if err != nil {
			writeAPIError(w, http.StatusBadGateway, "onvif_error", publicError(err))
			return
		}
		cam.ONVIF = node
		cam.MainURL, cam.SubURL = mainURL, subURL
	case config.SourceRTSP:
		cam.MainURL = in.MainURL
		cam.SubURL = in.SubURL
	default:
		writeAPIError(w, http.StatusBadRequest, "bad_request", "источник камеры: rtsp или onvif")
		return
	}
	if err := config.NormalizeCamera(&cam, now); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := validateMotionMode(cam); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	cams := append(s.app.Cameras(), cam)
	if err := s.app.SaveCameras(cams); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", publicError(err))
		return
	}
	s.app.Logger.Info("добавлена камера \"%s\" (%s, режим %s, источник %s)", cam.Name, cam.ID, cam.RecordMode, cam.Source)
	writeJSON(w, http.StatusCreated, map[string]any{"camera": s.cameraView(cam, nil)})
}

type cameraUpdateInput struct {
	Name          *string                  `json:"name"`
	Enabled       *bool                    `json:"enabled"`
	RecordMode    *string                  `json:"record_mode"`
	Schedule      *[]config.ScheduleWindow `json:"schedule"`
	RetentionDays *int                     `json:"retention_days"`
	MotionPreSec  *int                     `json:"motion_pre_sec"`
	MotionPostSec *int                     `json:"motion_post_sec"`
	LiveStream    *string                  `json:"live_stream"`
	MainURL       *string                  `json:"main_url"`
	SubURL        *string                  `json:"sub_url"`
	ClearSubURL   bool                     `json:"clear_sub_url"`
	ONVIF         *onvifInput              `json:"onvif"`
}

func (s *Server) handleCameraUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cam, ok := s.app.Camera(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "камера не найдена")
		return
	}
	var in cameraUpdateInput
	if err := decodeJSON(w, r, &in, 64<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	now := time.Now()
	if in.Name != nil {
		cam.Name = strings.TrimSpace(*in.Name)
	}
	if in.Enabled != nil {
		cam.Enabled = *in.Enabled
	}
	if in.RecordMode != nil {
		cam.RecordMode = *in.RecordMode
	}
	if in.Schedule != nil {
		cam.Schedule = *in.Schedule
	}
	if in.RetentionDays != nil {
		cam.RetentionDays = *in.RetentionDays
	}
	if in.MotionPreSec != nil {
		cam.MotionPreSec = *in.MotionPreSec
	}
	if in.MotionPostSec != nil {
		cam.MotionPostSec = *in.MotionPostSec
	}
	if in.LiveStream != nil {
		cam.LiveStream = *in.LiveStream
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	switch cam.Source {
	case config.SourceONVIF:
		if in.ONVIF != nil {
			node, mainURL, subURL, err := buildONVIF(ctx, cam.ONVIF, *in.ONVIF)
			if err != nil {
				writeAPIError(w, http.StatusBadGateway, "onvif_error", publicError(err))
				return
			}
			cam.ONVIF, cam.MainURL, cam.SubURL = node, mainURL, subURL
		} else if cam.ONVIF == nil || cam.MainURL == "" {
			writeAPIError(w, http.StatusBadRequest, "bad_request", "у ONVIF-камеры отсутствуют параметры подключения")
			return
		}
	case config.SourceRTSP:
		if in.ONVIF != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", "ONVIF-параметры нельзя задать RTSP-камере")
			return
		}
		if in.MainURL != nil && *in.MainURL != "" {
			cam.MainURL = *in.MainURL
		}
		if in.ClearSubURL {
			cam.SubURL = ""
		} else if in.SubURL != nil && *in.SubURL != "" {
			cam.SubURL = *in.SubURL
		}
	}
	cam.UpdatedAt = now
	if err := config.NormalizeCamera(&cam, now); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := validateMotionMode(cam); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	cams := s.app.Cameras()
	found := false
	for i := range cams {
		if cams[i].ID == id {
			cams[i] = cam
			found = true
			break
		}
	}
	if !found {
		writeAPIError(w, http.StatusNotFound, "not_found", "камера не найдена")
		return
	}
	if err := s.app.SaveCameras(cams); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", publicError(err))
		return
	}
	s.app.Logger.Info("изменена камера \"%s\" (%s)", cam.Name, cam.ID)
	writeJSON(w, http.StatusOK, map[string]any{"camera": s.cameraView(cam, nil)})
}

func (s *Server) handleCameraDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.app.Camera(id); !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "камера не найдена")
		return
	}
	deleteFiles := false
	if v := r.URL.Query().Get("delete_files"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", "delete_files: ожидается true или false")
			return
		}
		deleteFiles = b
	}
	if err := s.app.DeleteCamera(id, deleteFiles); err != nil {
		if _, still := s.app.Camera(id); !still {
			s.app.Logger.Warn("камера %s удалена, но архив удалить не удалось: %v", id, err)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "warning": publicError(err)})
			return
		}
		writeAPIError(w, http.StatusConflict, "delete_failed", publicError(err))
		return
	}
	s.app.Logger.Info("удалена камера %s (файлы: %v)", id, deleteFiles)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCameraDiscover(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	devices, err := onvif.Discover(ctx, 3*time.Second)
	resp := map[string]any{"devices": devices}
	if err != nil {
		resp["warning"] = publicError(err)
		if devices == nil {
			resp["devices"] = []onvif.DiscoveryDevice{}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type cameraTestInput struct {
	MainURL string `json:"main_url"`
	SubURL  string `json:"sub_url"`
}

type streamTestResult struct {
	OK    bool        `json:"ok"`
	Info  *probe.Info `json:"info,omitempty"`
	Error string      `json:"error,omitempty"`
}

func (s *Server) handleCameraTest(w http.ResponseWriter, r *http.Request) {
	var in cameraTestInput
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !config.ValidRTSP(in.MainURL) {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "основной поток: нужен URL rtsp:// или rtsps://")
		return
	}
	if in.SubURL != "" && !config.ValidRTSP(in.SubURL) {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "дополнительный поток: нужен URL rtsp:// или rtsps://")
		return
	}
	cfg := s.app.Config()
	testOne := func(raw string) streamTestResult {
		ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
		defer cancel()
		info, err := probe.Probe(ctx, cfg.Recording.FFprobe, raw, 15*time.Second)
		if err != nil {
			return streamTestResult{OK: false, Error: publicError(err)}
		}
		return streamTestResult{OK: true, Info: &info}
	}
	mainRes := testOne(in.MainURL)
	var subRes *streamTestResult
	if in.SubURL != "" {
		r := testOne(in.SubURL)
		subRes = &r
	}
	writeJSON(w, http.StatusOK, map[string]any{"main": mainRes, "sub": subRes})
}

func (s *Server) handleCameraProbe(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if _, err := s.app.ProbeCameraNow(ctx, id); err != nil {
		writeAPIError(w, http.StatusBadGateway, "probe_failed", publicError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runtime": s.app.Runtime(id)})
}

type ptzRequest struct {
	Pan  float64 `json:"pan"`
	Tilt float64 `json:"tilt"`
	Zoom float64 `json:"zoom"`
}

func (s *Server) onvifForCamera(id string) (config.Camera, *onvif.Client, error) {
	cam, ok := s.app.Camera(id)
	if !ok {
		return config.Camera{}, nil, errors.New("камера не найдена")
	}
	if cam.Source != config.SourceONVIF || cam.ONVIF == nil {
		return config.Camera{}, nil, errors.New("камера не поддерживает ONVIF")
	}
	deviceURL := cam.ONVIF.DeviceXAddr
	if deviceURL == "" {
		deviceURL = onvif.DeviceURL(cam.ONVIF.Host, cam.ONVIF.Port)
	}
	return cam, onvif.NewClient(deviceURL, cam.ONVIF.Username, cam.ONVIF.Password), nil
}

func (s *Server) handlePTZMove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cam, client, err := s.onvifForCamera(id)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "not_supported", err.Error())
		return
	}
	if cam.ONVIF == nil || !cam.ONVIF.HasPTZ || cam.ONVIF.PTZXAddr == "" {
		writeAPIError(w, http.StatusBadRequest, "not_supported", "камера не поддерживает PTZ")
		return
	}
	var req ptzRequest
	if err := decodeJSON(w, r, &req, 8<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if math.IsNaN(req.Pan) || math.IsNaN(req.Tilt) || math.IsNaN(req.Zoom) ||
		math.IsInf(req.Pan, 0) || math.IsInf(req.Tilt, 0) || math.IsInf(req.Zoom, 0) {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "некорректная скорость PTZ")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if err := client.PTZContinuousMove(ctx, cam.ONVIF.PTZXAddr, cam.ONVIF.MainProfile, req.Pan, req.Tilt, req.Zoom); err != nil {
		writeAPIError(w, http.StatusBadGateway, "ptz_error", publicError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePTZStop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cam, client, err := s.onvifForCamera(id)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "not_supported", err.Error())
		return
	}
	if cam.ONVIF == nil || !cam.ONVIF.HasPTZ || cam.ONVIF.PTZXAddr == "" {
		writeAPIError(w, http.StatusBadRequest, "not_supported", "камера не поддерживает PTZ")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if err := client.PTZStop(ctx, cam.ONVIF.PTZXAddr, cam.ONVIF.MainProfile); err != nil {
		writeAPIError(w, http.StatusBadGateway, "ptz_error", publicError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
