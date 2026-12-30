package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	Version = 1

	RecordContinuous = "continuous"
	RecordSchedule   = "schedule"
	RecordMotion     = "motion"
	RecordOff        = "off"

	SourceRTSP  = "rtsp"
	SourceONVIF = "onvif"

	LiveSub  = "sub"
	LiveMain = "main"

	RoleAdmin  = "admin"
	RoleViewer = "viewer"
)

var cameraIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,47}$`)
var timePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
var urlUserInfo = regexp.MustCompile(`(?i)^([a-z][a-z0-9+.-]*://)([^/@\s]+)@`)
var urlSecretQuery = regexp.MustCompile(`(?i)([?&](?:password|passwd|pass|pwd|token|secret|auth|key)=)([^&#\s]*)`)

type ServerConfig struct {
	Listen           string `json:"listen"`
	SessionTTLHours  int    `json:"session_ttl_hours"`
	TLSCert          string `json:"tls_cert,omitempty"`
	TLSKey           string `json:"tls_key,omitempty"`
	TrustProxyTLS    bool   `json:"trust_proxy_tls"`
	MaxLoginAttempts int    `json:"max_login_attempts"`
}

type StorageConfig struct {
	Root               string `json:"root"`
	MinFreeBytes       int64  `json:"min_free_bytes"`
	MaxBytes           int64  `json:"max_bytes"`
	MaintenanceSeconds int    `json:"maintenance_seconds"`
}

type RecordingConfig struct {
	SegmentSeconds    int    `json:"segment_seconds"`
	ProbeSeconds      int    `json:"probe_seconds"`
	FFmpeg            string `json:"ffmpeg"`
	FFprobe           string `json:"ffprobe"`
	StaleSegments     int    `json:"stale_segments"`
	MaxBackoffSeconds int    `json:"max_backoff_seconds"`
}

type LiveConfig struct {
	Enabled      bool   `json:"enabled"`
	Transport    string `json:"transport"`
	Go2rtc       string `json:"go2rtc"`
	APIListen    string `json:"api_listen"`
	RTSPListen   string `json:"rtsp_listen"`
	WebRTCListen string `json:"webrtc_listen"`
	WebRTCPublic string `json:"webrtc_public,omitempty"`
}

type MonitorConfig struct {
	IntervalSeconds   int     `json:"interval_seconds"`
	CPUHighPercent    float64 `json:"cpu_high_percent"`
	CPURecoverPercent float64 `json:"cpu_recover_percent"`
	MemLowPercent     float64 `json:"mem_low_percent"`
	MemRecoverPercent float64 `json:"mem_recover_percent"`
	GuardEnabled      bool    `json:"guard_enabled"`
	TargetMaxCameras  int     `json:"target_max_cameras"`
}

type Config struct {
	Version   int             `json:"version"`
	Server    ServerConfig    `json:"server"`
	Storage   StorageConfig   `json:"storage"`
	Recording RecordingConfig `json:"recording"`
	Live      LiveConfig      `json:"live"`
	Monitor   MonitorConfig   `json:"monitor"`
}

type ScheduleWindow struct {
	Days  []int  `json:"days"`  // ISO: 1 = Monday ... 7 = Sunday
	Start string `json:"start"` // HH:MM local time
	End   string `json:"end"`   // HH:MM local time, may be earlier than Start
}

type ProfileInfo struct {
	Token    string  `json:"token"`
	Name     string  `json:"name"`
	Encoding string  `json:"encoding"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	FPS      float64 `json:"fps"`
	Bitrate  int     `json:"bitrate"`
}

type ONVIFConfig struct {
	Host        string        `json:"host"`
	Port        int           `json:"port"`
	Username    string        `json:"username"`
	Password    string        `json:"password"`
	DeviceXAddr string        `json:"device_xaddr,omitempty"`
	MediaXAddr  string        `json:"media_xaddr,omitempty"`
	PTZXAddr    string        `json:"ptz_xaddr,omitempty"`
	EventsXAddr string        `json:"events_xaddr,omitempty"`
	MainProfile string        `json:"main_profile,omitempty"`
	SubProfile  string        `json:"sub_profile,omitempty"`
	Profiles    []ProfileInfo `json:"profiles,omitempty"`
	HasPTZ      bool          `json:"has_ptz"`
	HasEvents   bool          `json:"has_events"`
}

type Camera struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Enabled       bool             `json:"enabled"`
	Source        string           `json:"source"`
	RecordMode    string           `json:"record_mode"`
	Schedule      []ScheduleWindow `json:"schedule,omitempty"`
	RetentionDays int              `json:"retention_days"`
	MotionPreSec  int              `json:"motion_pre_sec"`
	MotionPostSec int              `json:"motion_post_sec"`
	LiveStream    string           `json:"live_stream"`
	MainURL       string           `json:"main_url,omitempty"`
	SubURL        string           `json:"sub_url,omitempty"`
	ONVIF         *ONVIFConfig     `json:"onvif,omitempty"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

func Default() Config {
	return Config{
		Version: Version,
		Server: ServerConfig{
			Listen:           "0.0.0.0:8088",
			SessionTTLHours:  12,
			MaxLoginAttempts: 5,
		},
		Storage: StorageConfig{
			Root:               "",
			MinFreeBytes:       2 << 30,
			MaxBytes:           0,
			MaintenanceSeconds: 30,
		},
		Recording: RecordingConfig{
			SegmentSeconds:    60,
			ProbeSeconds:      300,
			FFmpeg:            "ffmpeg",
			FFprobe:           "ffprobe",
			StaleSegments:     3,
			MaxBackoffSeconds: 30,
		},
		Live: LiveConfig{
			Enabled:      true,
			Transport:    "mse",
			Go2rtc:       "go2rtc",
			APIListen:    "127.0.0.1:11984",
			RTSPListen:   "127.0.0.1:18554",
			WebRTCListen: ":18555",
		},
		Monitor: MonitorConfig{
			IntervalSeconds:   5,
			CPUHighPercent:    80,
			CPURecoverPercent: 60,
			MemLowPercent:     8,
			MemRecoverPercent: 12,
			GuardEnabled:      true,
			TargetMaxCameras:  8,
		},
	}
}

func (c Config) Validate() error {
	if c.Version != Version {
		return fmt.Errorf("неподдерживаемая версия конфигурации: %d", c.Version)
	}
	if _, _, err := net.SplitHostPort(c.Server.Listen); err != nil {
		return fmt.Errorf("server.listen: %w", err)
	}
	if c.Server.SessionTTLHours < 1 || c.Server.SessionTTLHours > 720 {
		return errors.New("server.session_ttl_hours: допустимо 1..720")
	}
	if c.Server.MaxLoginAttempts < 3 || c.Server.MaxLoginAttempts > 20 {
		return errors.New("server.max_login_attempts: допустимо 3..20")
	}
	if (c.Server.TLSCert == "") != (c.Server.TLSKey == "") {
		return errors.New("server.tls_cert и server.tls_key должны задаваться вместе")
	}
	if c.Storage.MinFreeBytes < 64<<20 || c.Storage.MinFreeBytes > 1<<50 {
		return errors.New("storage.min_free_bytes: допустимо от 64 МиБ до 1 ТиБ")
	}
	if c.Storage.MaxBytes < 0 {
		return errors.New("storage.max_bytes не может быть отрицательным")
	}
	if c.Storage.MaxBytes > 0 && c.Storage.MaxBytes <= c.Storage.MinFreeBytes {
		return errors.New("storage.max_bytes должен быть больше storage.min_free_bytes")
	}
	if c.Storage.MaintenanceSeconds < 5 || c.Storage.MaintenanceSeconds > 3600 {
		return errors.New("storage.maintenance_seconds: допустимо 5..3600")
	}
	if c.Recording.SegmentSeconds < 10 || c.Recording.SegmentSeconds > 600 {
		return errors.New("recording.segment_seconds: допустимо 10..600")
	}
	if c.Recording.ProbeSeconds < 30 || c.Recording.ProbeSeconds > 3600 {
		return errors.New("recording.probe_seconds: допустимо 30..3600")
	}
	if c.Recording.StaleSegments < 2 || c.Recording.StaleSegments > 20 {
		return errors.New("recording.stale_segments: допустимо 2..20")
	}
	if c.Recording.MaxBackoffSeconds < 5 || c.Recording.MaxBackoffSeconds > 300 {
		return errors.New("recording.max_backoff_seconds: допустимо 5..300")
	}
	if strings.TrimSpace(c.Recording.FFmpeg) == "" || strings.TrimSpace(c.Recording.FFprobe) == "" {
		return errors.New("recording.ffmpeg и recording.ffprobe должны быть заданы")
	}
	if c.Live.Transport != "mse" && c.Live.Transport != "webrtc" {
		return errors.New("live.transport: допустимо mse или webrtc")
	}
	if c.Live.Enabled {
		host, _, err := net.SplitHostPort(c.Live.APIListen)
		if err != nil {
			return fmt.Errorf("live.api_listen: %w", err)
		}
		if host != "127.0.0.1" && host != "::1" && host != "localhost" {
			return errors.New("live.api_listen должен быть loopback-адресом: go2rtc API не должен быть доступен из сети")
		}
		for name, addr := range map[string]string{
			"live.api_listen":    c.Live.APIListen,
			"live.rtsp_listen":   c.Live.RTSPListen,
			"live.webrtc_listen": c.Live.WebRTCListen,
		} {
			if _, _, err := net.SplitHostPort(addr); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		if strings.TrimSpace(c.Live.Go2rtc) == "" {
			return errors.New("live.go2rtc: путь к go2rtc не задан")
		}
	}
	if c.Monitor.IntervalSeconds < 2 || c.Monitor.IntervalSeconds > 60 {
		return errors.New("monitor.interval_seconds: допустимо 2..60")
	}
	if c.Monitor.CPUHighPercent < 30 || c.Monitor.CPUHighPercent > 99 {
		return errors.New("monitor.cpu_high_percent: допустимо 30..99")
	}
	if c.Monitor.CPURecoverPercent < 10 || c.Monitor.CPURecoverPercent >= c.Monitor.CPUHighPercent {
		return errors.New("monitor.cpu_recover_percent должен быть меньше cpu_high_percent")
	}
	if c.Monitor.MemLowPercent < 2 || c.Monitor.MemLowPercent > 50 {
		return errors.New("monitor.mem_low_percent: допустимо 2..50")
	}
	if c.Monitor.MemRecoverPercent <= c.Monitor.MemLowPercent || c.Monitor.MemRecoverPercent > 80 {
		return errors.New("monitor.mem_recover_percent должен быть больше mem_low_percent")
	}
	if c.Monitor.TargetMaxCameras < 1 || c.Monitor.TargetMaxCameras > 16 {
		return errors.New("monitor.target_max_cameras: допустимо 1..16")
	}
	return nil
}

// ValidateCameras is exported for backup import and tests.
func ValidateCameras(cams []Camera) error { return validateCameras(cams) }

func NormalizeCamera(c *Camera, now time.Time) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		return errors.New("имя камеры не может быть пустым")
	}
	if len([]rune(c.Name)) > 80 {
		return errors.New("имя камеры длиннее 80 символов")
	}
	if strings.ContainsAny(c.Name, "\r\n\t\x00") {
		return errors.New("имя камеры содержит управляющие символы")
	}
	if c.ID == "" {
		return errors.New("id камеры не задан")
	}
	if !cameraIDPattern.MatchString(c.ID) {
		return errors.New("некорректный id камеры")
	}
	if c.Source != SourceRTSP && c.Source != SourceONVIF {
		return errors.New("источник камеры: rtsp или onvif")
	}
	if c.RecordMode == "" {
		c.RecordMode = RecordContinuous
	}
	switch c.RecordMode {
	case RecordContinuous, RecordSchedule, RecordMotion, RecordOff:
	default:
		return errors.New("режим записи: continuous, schedule, motion или off")
	}
	if c.RetentionDays == 0 {
		c.RetentionDays = 7
	}
	if c.RetentionDays < 1 || c.RetentionDays > 3650 {
		return errors.New("глубина хранения: 1..3650 дней")
	}
	if c.MotionPreSec < 0 || c.MotionPreSec > 120 || c.MotionPostSec < 0 || c.MotionPostSec > 120 {
		return errors.New("запас движения: 0..120 секунд")
	}
	if c.MotionPreSec == 0 && c.RecordMode == RecordMotion {
		c.MotionPreSec = 5
	}
	if c.MotionPostSec == 0 && c.RecordMode == RecordMotion {
		c.MotionPostSec = 10
	}
	if c.LiveStream == "" {
		c.LiveStream = LiveSub
	}
	if c.LiveStream != LiveSub && c.LiveStream != LiveMain {
		return errors.New("live_stream: sub или main")
	}
	if len(c.Schedule) > 32 {
		return errors.New("расписание: не более 32 интервалов")
	}
	for i := range c.Schedule {
		if err := ValidateWindow(c.Schedule[i]); err != nil {
			return fmt.Errorf("расписание[%d]: %w", i, err)
		}
	}
	if c.RecordMode == RecordSchedule && len(c.Schedule) == 0 {
		return errors.New("для записи по расписанию нужен хотя бы один интервал")
	}
	if c.Source == SourceRTSP {
		if !ValidRTSP(c.MainURL) {
			return errors.New("основной поток: нужен URL rtsp:// или rtsps://")
		}
		if c.SubURL != "" && !ValidRTSP(c.SubURL) {
			return errors.New("дополнительный поток: нужен URL rtsp:// или rtsps://")
		}
	}
	if c.Source == SourceONVIF {
		if c.ONVIF == nil {
			return errors.New("не заданы параметры ONVIF")
		}
		if strings.TrimSpace(c.ONVIF.Host) == "" {
			return errors.New("ONVIF: не задан хост")
		}
		if c.ONVIF.Port == 0 {
			c.ONVIF.Port = 80
		}
		if c.ONVIF.Port < 1 || c.ONVIF.Port > 65535 {
			return errors.New("ONVIF: некорректный порт")
		}
		if !ValidRTSP(c.MainURL) {
			return errors.New("ONVIF: основной поток не получен")
		}
		if c.ONVIF.MainProfile == "" {
			return errors.New("ONVIF: не выбран основной профиль")
		}
	}
	if c.UpdatedAt.IsZero() {
		c.UpdatedAt = now
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = c.UpdatedAt
	}
	return nil
}

func ValidRTSP(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "rtsp" && u.Scheme != "rtsps" {
		return false
	}
	if u.Host == "" {
		return false
	}
	if strings.ContainsAny(raw, "\r\n\t\x00") || len(raw) > 2048 {
		return false
	}
	return true
}

func ValidateWindow(w ScheduleWindow) error {
	if !timePattern.MatchString(w.Start) || !timePattern.MatchString(w.End) {
		return errors.New("время должно быть в формате ЧЧ:ММ")
	}
	if len(w.Days) == 0 {
		return errors.New("не выбраны дни")
	}
	seen := map[int]bool{}
	for _, d := range w.Days {
		if d < 1 || d > 7 {
			return errors.New("день недели вне диапазона 1..7")
		}
		if seen[d] {
			return errors.New("день недели указан дважды")
		}
		seen[d] = true
	}
	return nil
}

func parseMinutes(s string) int {
	var h, m int
	_, _ = fmt.Sscanf(s, "%d:%d", &h, &m)
	return h*60 + m
}

// WindowActive reports whether t is inside the window, using t's location.
// A window with End <= Start crosses midnight and belongs to the day it
// started on. Start == End means the whole day.
func WindowActive(w ScheduleWindow, t time.Time) bool {
	day := int(t.Weekday())
	if day == 0 {
		day = 7
	}
	start := parseMinutes(w.Start)
	end := parseMinutes(w.End)
	now := t.Hour()*60 + t.Minute()
	dayIn := func(d int) bool {
		for _, x := range w.Days {
			if x == d {
				return true
			}
		}
		return false
	}
	if start == end {
		return dayIn(day)
	}
	if start < end {
		return dayIn(day) && now >= start && now < end
	}
	// Crosses midnight: [start, 24:00) on the listed day, [00:00, end) next day.
	if now >= start {
		return dayIn(day)
	}
	if now < end {
		prev := day - 1
		if prev == 0 {
			prev = 7
		}
		return dayIn(prev)
	}
	return false
}

func ScheduleActive(windows []ScheduleWindow, t time.Time) bool {
	for _, w := range windows {
		if WindowActive(w, t) {
			return true
		}
	}
	return false
}

// MaskURL hides passwords and common secret query values.
func MaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "***"
	}
	// Work on the original string to keep "***" readable (url.UserPassword
	// percent-encodes asterisks).
	out := raw
	out = urlUserInfo.ReplaceAllStringFunc(out, func(part string) string {
		m := urlUserInfo.FindStringSubmatch(part)
		if len(m) != 3 {
			return part
		}
		info := m[2]
		if i := strings.IndexByte(info, ':'); i >= 0 {
			return m[1] + info[:i] + ":***@"
		}
		return part
	})
	out = urlSecretQuery.ReplaceAllString(out, `${1}***`)
	return out
}

func CameraByID(cams []Camera, id string) *Camera {
	for i := range cams {
		if cams[i].ID == id {
			return &cams[i]
		}
	}
	return nil
}

func CloneCamera(c Camera) Camera {
	out := c
	out.Schedule = append([]ScheduleWindow(nil), c.Schedule...)
	for i := range out.Schedule {
		out.Schedule[i].Days = append([]int(nil), c.Schedule[i].Days...)
	}
	if c.ONVIF != nil {
		v := *c.ONVIF
		v.Profiles = append([]ProfileInfo(nil), c.ONVIF.Profiles...)
		out.ONVIF = &v
	}
	return out
}
