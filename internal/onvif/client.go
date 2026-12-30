package onvif

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
)

const (
	soapNS = "http://www.w3.org/2003/05/soap-envelope"
	tdsNS  = "http://www.onvif.org/ver10/device/wsdl"
	trtNS  = "http://www.onvif.org/ver10/media/wsdl"
	tptzNS = "http://www.onvif.org/ver20/ptz/wsdl"
	tevNS  = "http://www.onvif.org/ver10/events/wsdl"
	ttNS   = "http://www.onvif.org/ver10/schema"
	wsseNS = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd"
	wsuNS  = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd"
	wsntNS = "http://docs.oasis-open.org/wsn/b-2"
	wsaNS  = "http://www.w3.org/2005/08/addressing"
	tdnNS  = "http://www.onvif.org/ver10/network/wsdl"
	wsddNS = "http://schemas.xmlsoap.org/ws/2005/04/discovery"
)

type Client struct {
	deviceURL string
	username  string
	password  string
	http      *http.Client
}

// NewClient creates a client for a device service URL, e.g.
// http://192.168.1.10/onvif/device_service. Redirects are not followed.
func NewClient(deviceURL, username, password string) *Client {
	return &Client{
		deviceURL: deviceURL,
		username:  username,
		password:  password,
		http: &http.Client{
			Timeout: 0,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
			Transport: &http.Transport{
				Proxy:                 nil,
				MaxIdleConns:          4,
				IdleConnTimeout:       30 * time.Second,
				TLSHandshakeTimeout:   8 * time.Second,
				ResponseHeaderTimeout: 0,
			},
		},
	}
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (c *Client) securityHeader() string {
	if c.username == "" && c.password == "" {
		return ""
	}
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	created := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	h := sha1.New()
	h.Write(nonce)
	h.Write([]byte(created))
	h.Write([]byte(c.password))
	digest := base64.StdEncoding.EncodeToString(h.Sum(nil))
	nonceB64 := base64.StdEncoding.EncodeToString(nonce)
	return `<wsse:Security env:mustUnderstand="true">` +
		`<wsse:UsernameToken>` +
		`<wsse:Username>` + xmlEscape(c.username) + `</wsse:Username>` +
		`<wsse:Password Type="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-username-token-profile-1.0#PasswordDigest">` + digest + `</wsse:Password>` +
		`<wsse:Nonce EncodingType="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-soap-message-security-1.0#Base64Binary">` + nonceB64 + `</wsse:Nonce>` +
		`<wsu:Created>` + created + `</wsu:Created>` +
		`</wsse:UsernameToken></wsse:Security>`
}

func (c *Client) envelope(action, body string) []byte {
	security := c.securityHeader()
	header := ""
	if security != "" {
		header = "<env:Header>" + security + "</env:Header>"
	}
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<env:Envelope xmlns:env="` + soapNS + `" xmlns:tds="` + tdsNS + `" xmlns:trt="` + trtNS +
		`" xmlns:tptz="` + tptzNS + `" xmlns:tev="` + tevNS + `" xmlns:tt="` + ttNS +
		`" xmlns:wsse="` + wsseNS + `" xmlns:wsu="` + wsuNS + `" xmlns:wsnt="` + wsntNS +
		`" xmlns:wsa5="` + wsaNS + `" xmlns:tdn="` + tdnNS + `">` + header +
		`<env:Body>` + body + `</env:Body></env:Envelope>`)
}

type soapEnvelope struct {
	Body struct {
		Inner []byte `xml:",innerxml"`
	} `xml:"Body"`
}

type soapFault12 struct {
	Code struct {
		Value string `xml:"Value"`
	} `xml:"Code"`
	Reason struct {
		Text string `xml:"Text"`
	} `xml:"Reason"`
}

type soapFault11 struct {
	Code   string `xml:"faultcode"`
	String string `xml:"faultstring"`
}

func faultFromBody(inner []byte) error {
	if !bytes.Contains(inner, []byte(":Fault")) && !bytes.Contains(inner, []byte("<Fault")) {
		return nil
	}
	var f12 soapFault12
	if err := xml.Unmarshal(inner, &f12); err == nil {
		msg := strings.TrimSpace(f12.Reason.Text)
		if msg == "" {
			msg = strings.TrimSpace(f12.Code.Value)
		}
		if msg != "" {
			return errors.New("ONVIF fault: " + msg)
		}
	}
	var f11 soapFault11
	if err := xml.Unmarshal(inner, &f11); err == nil {
		msg := strings.TrimSpace(f11.String)
		if msg == "" {
			msg = strings.TrimSpace(f11.Code)
		}
		if msg != "" {
			return errors.New("ONVIF fault: " + msg)
		}
	}
	return errors.New("ONVIF fault")
}

func (c *Client) call(ctx context.Context, xaddr, action, body string, out any) error {
	if xaddr == "" {
		xaddr = c.deviceURL
	}
	if !ValidDeviceURL(xaddr) {
		return errors.New("ONVIF: некорректный адрес сервиса")
	}
	reqBody := c.envelope(action, body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, xaddr, bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", `application/soap+xml; charset=utf-8; action="`+action+`"`)
	req.Header.Set("SOAPAction", `"`+action+`"`)
	req.Header.Set("Accept", "application/soap+xml, application/xml")
	req.Header.Set("User-Agent", "Netcraze-NVR-Manager")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("ONVIF: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("WWW-Authenticate")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		auth := basicOrDigestHeader(challenge, c.username, c.password, http.MethodPost, req.URL.RequestURI())
		if auth == "" {
			return errors.New("ONVIF: устройство требует авторизацию")
		}
		req2, err := http.NewRequestWithContext(ctx, http.MethodPost, xaddr, bytes.NewReader(reqBody))
		if err != nil {
			return err
		}
		req2.Header = req.Header.Clone()
		req2.Header.Set("Authorization", auth)
		resp, err = c.http.Do(req2)
		if err != nil {
			return fmt.Errorf("ONVIF: %w", err)
		}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("ONVIF: чтение ответа: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var env soapEnvelope
		if xml.Unmarshal(data, &env) == nil {
			if ferr := faultFromBody(env.Body.Inner); ferr != nil {
				return ferr
			}
		}
		return fmt.Errorf("ONVIF: HTTP %d", resp.StatusCode)
	}
	var env soapEnvelope
	if err := xml.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("ONVIF: некорректный SOAP: %w", err)
	}
	if ferr := faultFromBody(env.Body.Inner); ferr != nil {
		return ferr
	}
	if out != nil {
		if err := xml.Unmarshal(env.Body.Inner, out); err != nil {
			return fmt.Errorf("ONVIF: разбор ответа: %w", err)
		}
	}
	return nil
}

func md5Hex(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

// basicOrDigestHeader handles the two HTTP auth schemes used by cameras.
func basicOrDigestHeader(challenge, user, pass, method, uri string) string {
	challenge = strings.TrimSpace(challenge)
	if challenge == "" {
		return ""
	}
	lower := strings.ToLower(challenge)
	if strings.HasPrefix(lower, "basic") {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	}
	if !strings.HasPrefix(lower, "digest ") {
		return ""
	}
	params := parseAuthParams(challenge[len("digest "):])
	realm := params["realm"]
	nonce := params["nonce"]
	opaque := params["opaque"]
	qop := params["qop"]
	algorithm := strings.ToUpper(params["algorithm"])
	if algorithm == "" {
		algorithm = "MD5"
	}
	if algorithm != "MD5" {
		return ""
	}
	nc := "00000001"
	cnonce := make([]byte, 8)
	_, _ = rand.Read(cnonce)
	cnonceHex := hex.EncodeToString(cnonce)
	ha1 := md5Hex(user + ":" + realm + ":" + pass)
	ha2 := md5Hex(method + ":" + uri)
	response := ""
	qopUsed := ""
	if strings.Contains(qop, "auth") {
		qopUsed = "auth"
		response = md5Hex(ha1 + ":" + nonce + ":" + nc + ":" + cnonceHex + ":" + qopUsed + ":" + ha2)
	} else {
		response = md5Hex(ha1 + ":" + nonce + ":" + ha2)
	}
	var b strings.Builder
	b.WriteString(`Digest username="` + strings.ReplaceAll(user, `"`, `\"`) + `", realm="` + strings.ReplaceAll(realm, `"`, `\"`) + `", nonce="` + nonce + `", uri="` + uri + `", response="` + response + `"`)
	if opaque != "" {
		b.WriteString(`, opaque="` + opaque + `"`)
	}
	b.WriteString(`, algorithm=MD5`)
	if qopUsed != "" {
		b.WriteString(`, qop=auth, nc=` + nc + `, cnonce="` + cnonceHex + `"`)
	}
	return b.String()
}

func parseAuthParams(s string) map[string]string {
	out := map[string]string{}
	for len(s) > 0 {
		s = strings.TrimLeft(s, " ,\t")
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(s[:eq]))
		s = s[eq+1:]
		var val string
		if strings.HasPrefix(s, `"`) {
			s = s[1:]
			end := strings.IndexByte(s, '"')
			if end < 0 {
				val = s
				s = ""
			} else {
				val = s[:end]
				s = s[end+1:]
			}
		} else {
			end := strings.IndexAny(s, ", ")
			if end < 0 {
				val = s
				s = ""
			} else {
				val = s[:end]
				s = s[end+1:]
			}
		}
		out[key] = val
	}
	return out
}

func (c *Client) GetDeviceInformation(ctx context.Context) (DeviceInfo, error) {
	type response struct {
		Manufacturer    string `xml:"Manufacturer"`
		Model           string `xml:"Model"`
		FirmwareVersion string `xml:"FirmwareVersion"`
		SerialNumber    string `xml:"SerialNumber"`
		HardwareID      string `xml:"HardwareId"`
	}
	var r response
	body := `<tds:GetDeviceInformation/>`
	if err := c.call(ctx, c.deviceURL, tdsNS+"/GetDeviceInformation", body, &r); err != nil {
		return DeviceInfo{}, err
	}
	return DeviceInfo{
		Manufacturer: r.Manufacturer, Model: r.Model, FirmwareVersion: r.FirmwareVersion,
		SerialNumber: r.SerialNumber, HardwareID: r.HardwareID,
	}, nil
}

func (c *Client) GetCapabilities(ctx context.Context) (Capabilities, error) {
	var r struct {
		Capabilities struct {
			Media struct {
				XAddr string `xml:"XAddr"`
			} `xml:"Media"`
			PTZ struct {
				XAddr string `xml:"XAddr"`
			} `xml:"PTZ"`
			Events struct {
				XAddr string `xml:"XAddr"`
			} `xml:"Events"`
		} `xml:"Capabilities"`
	}
	body := `<tds:GetCapabilities><tds:Category>All</tds:Category></tds:GetCapabilities>`
	if err := c.call(ctx, c.deviceURL, tdsNS+"/GetCapabilities", body, &r); err != nil {
		// Some older cameras reject Category=All; ONVIF also allows an empty
		// GetCapabilities request.
		if err2 := c.call(ctx, c.deviceURL, tdsNS+"/GetCapabilities", `<tds:GetCapabilities/>`, &r); err2 != nil {
			return Capabilities{}, err
		}
	}
	caps := Capabilities{
		DeviceXAddr: c.deviceURL,
		MediaXAddr:  NormalizeXAddr(c.deviceURL, r.Capabilities.Media.XAddr),
		PTZXAddr:    NormalizeXAddr(c.deviceURL, r.Capabilities.PTZ.XAddr),
		EventsXAddr: NormalizeXAddr(c.deviceURL, r.Capabilities.Events.XAddr),
	}
	caps.HasPTZ = caps.PTZXAddr != ""
	caps.HasEvents = caps.EventsXAddr != ""
	if caps.MediaXAddr == "" {
		caps.MediaXAddr = c.deviceURL
	}
	return caps, nil
}

func (c *Client) GetProfiles(ctx context.Context, mediaXAddr string) ([]config.ProfileInfo, error) {
	if mediaXAddr == "" {
		mediaXAddr = c.deviceURL
	}
	type encoder struct {
		Name       string `xml:"Name"`
		Encoding   string `xml:"Encoding"`
		Resolution struct {
			Width  int `xml:"Width"`
			Height int `xml:"Height"`
		} `xml:"Resolution"`
		RateControl struct {
			FrameRateLimit float64 `xml:"FrameRateLimit"`
			BitrateLimit   int     `xml:"BitrateLimit"`
		} `xml:"RateControl"`
	}
	var r struct {
		Profiles []struct {
			Token   string  `xml:"token,attr"`
			Name    string  `xml:"Name"`
			Encoder encoder `xml:"VideoEncoderConfiguration"`
		} `xml:"Profiles"`
	}
	if err := c.call(ctx, mediaXAddr, trtNS+"/GetProfiles", `<trt:GetProfiles/>`, &r); err != nil {
		return nil, err
	}
	out := make([]config.ProfileInfo, 0, len(r.Profiles))
	for _, p := range r.Profiles {
		if p.Token == "" || p.Encoder.Encoding == "" {
			continue
		}
		enc := strings.ToLower(strings.TrimSpace(p.Encoder.Encoding))
		if enc == "hevc" {
			enc = "h265"
		}
		out = append(out, config.ProfileInfo{
			Token:    p.Token,
			Name:     strings.TrimSpace(p.Name),
			Encoding: enc,
			Width:    p.Encoder.Resolution.Width,
			Height:   p.Encoder.Resolution.Height,
			FPS:      p.Encoder.RateControl.FrameRateLimit,
			Bitrate:  p.Encoder.RateControl.BitrateLimit, // ONVIF uses kbit/s
		})
	}
	if len(out) == 0 {
		return nil, errors.New("ONVIF: камера не вернула видеопрофили")
	}
	return out, nil
}

func (c *Client) GetStreamURI(ctx context.Context, mediaXAddr, profileToken string) (string, error) {
	if mediaXAddr == "" {
		mediaXAddr = c.deviceURL
	}
	var r struct {
		MediaURI struct {
			Uri string `xml:"Uri"`
		} `xml:"MediaUri"`
	}
	body := `<trt:GetStreamUri><trt:StreamSetup><tt:Stream>RTP-Unicast</tt:Stream>` +
		`<tt:Transport><tt:Protocol>RTSP</tt:Protocol></tt:Transport></trt:StreamSetup>` +
		`<trt:ProfileToken>` + xmlEscape(profileToken) + `</trt:ProfileToken></trt:GetStreamUri>`
	if err := c.call(ctx, mediaXAddr, trtNS+"/GetStreamUri", body, &r); err != nil {
		return "", err
	}
	raw := strings.TrimSpace(r.MediaURI.Uri)
	if raw == "" {
		return "", errors.New("ONVIF: камера не вернула RTSP URL")
	}
	return injectCredentials(raw, c.username, c.password)
}

func injectCredentials(raw, user, pass string) (string, error) {
	raw = strings.TrimSpace(raw)
	if strings.ContainsAny(raw, "\r\n\t\x00") {
		return "", errors.New("ONVIF: некорректный RTSP URL")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("ONVIF: некорректный RTSP URL")
	}
	if u.Scheme != "rtsp" && u.Scheme != "rtsps" {
		return "", errors.New("ONVIF: неожиданная схема RTSP URL")
	}
	if u.User == nil && user != "" {
		u.User = url.UserPassword(user, pass)
	}
	out := u.String()
	if !config.ValidRTSP(out) {
		return "", errors.New("ONVIF: RTSP URL не прошёл проверку")
	}
	return out, nil
}

func (c *Client) PTZContinuousMove(ctx context.Context, ptzXAddr, profileToken string, pan, tilt, zoom float64) error {
	if ptzXAddr == "" {
		return errors.New("PTZ: камера не поддерживает управление")
	}
	clamp := func(v float64) float64 {
		if v > 1 {
			return 1
		}
		if v < -1 {
			return -1
		}
		return v
	}
	pan, tilt, zoom = clamp(pan), clamp(tilt), clamp(zoom)
	body := `<tptz:ContinuousMove><tptz:ProfileToken>` + xmlEscape(profileToken) + `</tptz:ProfileToken>` +
		`<tptz:Velocity><tt:PanTilt x="` + strconv.FormatFloat(pan, 'f', 3, 64) + `" y="` + strconv.FormatFloat(tilt, 'f', 3, 64) + `"/>` +
		`<tt:Zoom x="` + strconv.FormatFloat(zoom, 'f', 3, 64) + `"/></tptz:Velocity></tptz:ContinuousMove>`
	return c.call(ctx, ptzXAddr, tptzNS+"/ContinuousMove", body, nil)
}

func (c *Client) PTZStop(ctx context.Context, ptzXAddr, profileToken string) error {
	if ptzXAddr == "" {
		return errors.New("PTZ: камера не поддерживает управление")
	}
	body := `<tptz:Stop><tptz:ProfileToken>` + xmlEscape(profileToken) + `</tptz:ProfileToken>` +
		`<tptz:PanTilt>true</tptz:PanTilt><tptz:Zoom>true</tptz:Zoom></tptz:Stop>`
	return c.call(ctx, ptzXAddr, tptzNS+"/Stop", body, nil)
}

// Connect discovers device info, media capabilities and profiles. Missing
// optional capabilities (PTZ, events) do not fail the connection.
func Connect(ctx context.Context, deviceURL, username, password string) (*Resolved, error) {
	if !ValidDeviceURL(deviceURL) {
		return nil, errors.New("ONVIF: некорректный адрес устройства")
	}
	c := NewClient(deviceURL, username, password)
	res := &Resolved{Capabilities: Capabilities{DeviceXAddr: deviceURL}}
	// Device information is optional: some inexpensive cameras omit it.
	if info, err := c.GetDeviceInformation(ctx); err == nil {
		res.Device = info
	}
	caps, err := c.GetCapabilities(ctx)
	if err != nil {
		caps = Capabilities{DeviceXAddr: deviceURL, MediaXAddr: deviceURL}
	}
	if caps.MediaXAddr == "" {
		caps.MediaXAddr = deviceURL
	}
	res.Capabilities = caps
	profiles, err := c.GetProfiles(ctx, caps.MediaXAddr)
	if err != nil {
		return nil, err
	}
	res.Profiles = profiles
	return res, nil
}

func SafeError(err error) string {
	if err == nil {
		return ""
	}
	msg := logx.Redact(err.Error())
	if len(msg) > 400 {
		msg = msg[:400]
	}
	return msg
}
