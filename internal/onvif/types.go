// Package onvif is a small ONVIF client covering only what the NVR needs:
// WS-Discovery, device/media capabilities, media profiles, stream URIs, PTZ
// and PullPoint motion events. It uses SOAP 1.2 with WS-Security
// UsernameToken (PasswordDigest) and also answers HTTP Basic/Digest challenges.
package onvif

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
)

type DeviceInfo struct {
	Manufacturer    string `json:"manufacturer"`
	Model           string `json:"model"`
	FirmwareVersion string `json:"firmware_version"`
	SerialNumber    string `json:"serial_number"`
	HardwareID      string `json:"hardware_id"`
}

type Capabilities struct {
	DeviceXAddr string
	MediaXAddr  string
	PTZXAddr    string
	EventsXAddr string
	HasPTZ      bool
	HasEvents   bool
}

type Resolved struct {
	Device       DeviceInfo
	Capabilities Capabilities
	Profiles     []config.ProfileInfo
}

func DeviceURL(host string, port int) string {
	host = strings.TrimSpace(host)
	if port == 0 {
		port = 80
	}
	if strings.Contains(host, "://") {
		return host
	}
	return "http://" + net.JoinHostPort(host, fmt.Sprintf("%d", port)) + "/onvif/device_service"
}

func NormalizeXAddr(deviceURL, xaddr string) string {
	xaddr = strings.TrimSpace(xaddr)
	if xaddr == "" {
		return ""
	}
	base, err := url.Parse(deviceURL)
	if err != nil {
		return xaddr
	}
	u, err := url.Parse(xaddr)
	if err != nil {
		return xaddr
	}
	if u.Scheme == "" || u.Host == "" {
		return base.ResolveReference(u).String()
	}
	return u.String()
}

func ValidDeviceURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.Host == "" || u.User != nil {
		return false
	}
	if len(raw) > 2048 || strings.ContainsAny(raw, "\r\n\t\x00") {
		return false
	}
	return true
}
