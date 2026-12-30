package onvif

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	wsseNonce   = regexp.MustCompile(`<wsse:Nonce[^>]*>([^<]+)</wsse:Nonce>`)
	wsseCreated = regexp.MustCompile(`<wsu:Created>([^<]+)</wsu:Created>`)
	wsseDigest  = regexp.MustCompile(`<wsse:Password[^>]*>([^<]+)</wsse:Password>`)
	actionRE    = regexp.MustCompile(`action="([^"]+)"`)
)

func checkWSSE(body []byte, user, pass string) bool {
	if !strings.Contains(string(body), "<wsse:Username>"+user+"</wsse:Username>") {
		return false
	}
	n := wsseNonce.FindSubmatch(body)
	c := wsseCreated.FindSubmatch(body)
	d := wsseDigest.FindSubmatch(body)
	if n == nil || c == nil || d == nil {
		return false
	}
	nonce, err := base64.StdEncoding.DecodeString(string(n[1]))
	if err != nil {
		return false
	}
	h := sha1.New()
	h.Write(nonce)
	h.Write(c[1])
	h.Write([]byte(pass))
	return base64.StdEncoding.EncodeToString(h.Sum(nil)) == string(d[1])
}

func testAction(r *http.Request) string {
	if m := actionRE.FindStringSubmatch(r.Header.Get("Content-Type")); len(m) == 2 {
		return m[1]
	}
	return ""
}

func testSOAPEnvelope(inner string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema" xmlns:tev="http://www.onvif.org/ver10/events/wsdl" xmlns:wsnt="http://docs.oasis-open.org/wsn/b-2"><env:Body>` + inner + `</env:Body></env:Envelope>`
}

func TestConnectProfilesStreamsPTZAndDigest(t *testing.T) {
	var srv *httptest.Server
	var mu sync.Mutex
	unauthorized := 0
	ptzCalls := 0
	mediaCalls := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			mu.Lock()
			unauthorized++
			mu.Unlock()
			w.Header().Set("WWW-Authenticate", `Digest realm="testcam", nonce="abc123", qop="auth", algorithm=MD5`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Digest ") {
			t.Errorf("expected Digest Authorization, got %q", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		if !checkWSSE(body, "admin", "secret") {
			// The test intentionally also calls Connect with a wrong password;
			// reject those requests without failing the test.
			w.WriteHeader(http.StatusForbidden)
			return
		}
		action := testAction(r)
		var inner string
		switch {
		case strings.HasSuffix(action, "/GetDeviceInformation"):
			inner = `<tds:GetDeviceInformationResponse><tds:Manufacturer>TestCam</tds:Manufacturer><tds:Model>Camera 3000</tds:Model><tds:FirmwareVersion>1.2.3</tds:FirmwareVersion><tds:SerialNumber>SN1</tds:SerialNumber><tds:HardwareId>HW1</tds:HardwareId></tds:GetDeviceInformationResponse>`
		case strings.HasSuffix(action, "/GetCapabilities"):
			inner = `<tds:GetCapabilitiesResponse><tds:Capabilities><tt:Media><tt:XAddr>` + srv.URL + `/onvif/media</tt:XAddr></tt:Media><tt:PTZ><tt:XAddr>` + srv.URL + `/onvif/ptz</tt:XAddr></tt:PTZ><tt:Events><tt:XAddr>` + srv.URL + `/onvif/events</tt:XAddr></tt:Events></tds:Capabilities></tds:GetCapabilitiesResponse>`
		case strings.HasSuffix(action, "/GetProfiles"):
			mu.Lock()
			mediaCalls++
			mu.Unlock()
			inner = `<trt:GetProfilesResponse><trt:Profiles token="main"><tt:Name>Main stream</tt:Name><tt:VideoEncoderConfiguration><tt:Name>main</tt:Name><tt:Encoding>H264</tt:Encoding><tt:Resolution><tt:Width>1920</tt:Width><tt:Height>1080</tt:Height></tt:Resolution><tt:RateControl><tt:FrameRateLimit>25</tt:FrameRateLimit><tt:BitrateLimit>4096</tt:BitrateLimit></tt:RateControl></tt:VideoEncoderConfiguration></trt:Profiles><trt:Profiles token="sub"><tt:Name>Sub stream</tt:Name><tt:VideoEncoderConfiguration><tt:Name>sub</tt:Name><tt:Encoding>H265</tt:Encoding><tt:Resolution><tt:Width>640</tt:Width><tt:Height>360</tt:Height></tt:Resolution><tt:RateControl><tt:FrameRateLimit>15</tt:FrameRateLimit><tt:BitrateLimit>512</tt:BitrateLimit></tt:RateControl></tt:VideoEncoderConfiguration></trt:Profiles></trt:GetProfilesResponse>`
		case strings.HasSuffix(action, "/GetStreamUri"):
			token := "main"
			if strings.Contains(string(body), "<trt:ProfileToken>sub</trt:ProfileToken>") {
				token = "sub"
			}
			inner = `<trt:GetStreamUriResponse><trt:MediaUri><tt:Uri>rtsp://127.0.0.1/live/` + token + `?channel=1</tt:Uri></trt:MediaUri></trt:GetStreamUriResponse>`
		case strings.HasSuffix(action, "/ContinuousMove"), strings.HasSuffix(action, "/Stop"):
			mu.Lock()
			ptzCalls++
			mu.Unlock()
			inner = `<tptz:ContinuousMoveResponse xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl"/>`
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/soap+xml; charset=utf-8")
		_, _ = io.WriteString(w, testSOAPEnvelope(inner))
	})
	srv = httptest.NewServer(handler)
	defer srv.Close()
	deviceURL := srv.URL + "/onvif/device_service"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := Connect(ctx, deviceURL, "admin", "secret")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if res.Device.Manufacturer != "TestCam" || res.Device.Model != "Camera 3000" {
		t.Errorf("device info = %+v", res.Device)
	}
	if len(res.Profiles) != 2 {
		t.Fatalf("profiles = %+v", res.Profiles)
	}
	if res.Profiles[0].Token != "main" || res.Profiles[0].Encoding != "h264" ||
		res.Profiles[0].Width != 1920 || res.Profiles[0].FPS != 25 || res.Profiles[0].Bitrate != 4096 {
		t.Errorf("main profile parsed wrong: %+v", res.Profiles[0])
	}
	if res.Profiles[1].Encoding != "h265" || res.Profiles[1].Height != 360 {
		t.Errorf("sub profile parsed wrong: %+v", res.Profiles[1])
	}
	if !res.Capabilities.HasPTZ || !res.Capabilities.HasEvents || res.Capabilities.MediaXAddr != srv.URL+"/onvif/media" {
		t.Errorf("capabilities = %+v", res.Capabilities)
	}
	mu.Lock()
	ua := unauthorized
	mu.Unlock()
	if ua == 0 {
		t.Error("HTTP Digest challenge was not exercised")
	}
	c := NewClient(deviceURL, "admin", "secret")
	uri, err := c.GetStreamURI(ctx, res.Capabilities.MediaXAddr, "sub")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(uri, "rtsp://admin:secret@127.0.0.1/live/sub") {
		t.Errorf("credentials not injected/preserved: %s", uri)
	}
	if err := c.PTZContinuousMove(ctx, res.Capabilities.PTZXAddr, "main", 0.5, -0.25, 0); err != nil {
		t.Fatal(err)
	}
	if err := c.PTZStop(ctx, res.Capabilities.PTZXAddr, "main"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	ptz := ptzCalls
	mu.Unlock()
	if ptz != 2 {
		t.Errorf("PTZ calls = %d, want 2", ptz)
	}
	// Wrong password must fail, not silently use cached data.
	if _, err := Connect(ctx, deviceURL, "admin", "wrong"); err == nil {
		t.Error("Connect with wrong password must fail")
	}
}

func TestParseProbeMatchesAndMotionExtraction(t *testing.T) {
	data := []byte(`<?xml version="1.0"?><e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope" xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery" xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing"><e:Body><d:ProbeMatches><d:ProbeMatch><a:EndpointReference><a:Address>urn:uuid:1</a:Address></a:EndpointReference><d:Types>dn:NetworkVideoTransmitter</d:Types><d:Scopes>onvif://www.onvif.org/name/Front%20Door onvif://www.onvif.org/hardware/NC-Cam onvif://www.onvif.org/location/Hall</d:Scopes><d:XAddrs>http://192.168.1.50/onvif/device_service</d:XAddrs></d:ProbeMatch></d:ProbeMatches></e:Body></e:Envelope>`)
	d, err := parseProbeMatches(data, "192.168.1.50")
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "Front Door" || d.Hardware != "NC-Cam" || d.Location != "Hall" || len(d.XAddrs) != 1 {
		t.Errorf("discovery parsed wrong: %+v", d)
	}
	active, ok := pullMessage{Topic: "tns1:RuleEngine/CellMotionDetector/Motion", DataItems: []dataItem{{Name: "IsMotion", Value: "true"}}}.parseMotion()
	if !ok || !active {
		t.Error("motion=true not detected")
	}
	active, ok = pullMessage{Topic: "tns1:VideoSource/MotionAlarm", DataItems: []dataItem{{Name: "State", Value: "false"}}}.parseMotion()
	if !ok || active {
		t.Error("motion=false not detected")
	}
	if _, ok := (pullMessage{Topic: "tns1:VideoSource/ImageTooDark"}).parseMotion(); ok {
		t.Error("non-motion topic must be ignored")
	}
}

func TestWatchMotionPullPoint(t *testing.T) {
	var srv *httptest.Server
	var mu sync.Mutex
	polls := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !checkWSSE(body, "admin", "secret") {
			t.Errorf("bad WS-Security")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		action := testAction(r)
		var inner string
		switch {
		case strings.HasSuffix(action, "/CreatePullPointSubscription"):
			inner = `<tev:CreatePullPointSubscriptionResponse><tev:SubscriptionReference><wsa5:Address xmlns:wsa5="http://www.w3.org/2005/08/addressing">` + srv.URL + `/onvif/subscription</wsa5:Address></tev:SubscriptionReference></tev:CreatePullPointSubscriptionResponse>`
		case strings.HasSuffix(action, "/PullMessages"):
			mu.Lock()
			polls++
			first := polls == 1
			mu.Unlock()
			if !first {
				// Long-poll until the client cancels.
				select {
				case <-r.Context().Done():
					return
				case <-time.After(2 * time.Second):
				}
				inner = `<tev:PullMessagesResponse></tev:PullMessagesResponse>`
			} else {
				inner = `<tev:PullMessagesResponse><tev:NotificationMessage><wsnt:Topic Dialect="http://www.onvif.org/ver10/tev/topicExpression/ConcreteSet">tns1:RuleEngine/CellMotionDetector/Motion</wsnt:Topic><wsnt:Message><tt:Message><tt:Data><tt:SimpleItem Name="IsMotion" Value="true"/></tt:Data></tt:Message></wsnt:Message></tev:NotificationMessage></tev:PullMessagesResponse>`
			}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/soap+xml")
		_, _ = io.WriteString(w, testSOAPEnvelope(inner))
	})
	srv = httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c := NewClient(srv.URL+"/onvif/device_service", "admin", "secret")
	ready := make(chan struct{}, 1)
	events := make(chan bool, 1)
	done := make(chan error, 1)
	go func() {
		err := c.WatchMotion(ctx, srv.URL+"/onvif/events", func() { ready <- struct{}{} }, func(active bool, at time.Time) {
			select {
			case events <- active:
			default:
			}
		})
		done <- err
	}()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("subscription not ready")
	}
	select {
	case active := <-events:
		if !active {
			t.Error("expected active motion event")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no motion event received")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("WatchMotion returned error on cancel: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("WatchMotion did not stop on cancel")
	}
}

func TestNoAuthSecurityHeader(t *testing.T) {
	c := NewClient("http://127.0.0.1/onvif/device_service", "", "")
	if h := c.securityHeader(); h != "" {
		t.Errorf("empty credentials must not add WS-Security header: %s", h)
	}
	c = NewClient("http://127.0.0.1/onvif/device_service", "admin", "secret")
	h := c.securityHeader()
	if !strings.Contains(h, "PasswordDigest") || !strings.Contains(h, "admin") {
		t.Errorf("security header malformed: %s", h)
	}
	if !checkWSSE([]byte(h), "admin", "secret") {
		t.Errorf("own WS-Security digest does not verify: %s", h)
	}
}
