package onvif

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

type DiscoveryDevice struct {
	EndpointRef string   `json:"endpoint_ref"`
	XAddrs      []string `json:"xaddrs"`
	Address     string   `json:"address"`
	Name        string   `json:"name"`
	Hardware    string   `json:"hardware"`
	Location    string   `json:"location"`
	Scopes      []string `json:"scopes"`
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return "urn:uuid:" + hex.EncodeToString(b[0:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" + hex.EncodeToString(b[8:10]) + "-" + hex.EncodeToString(b[10:16])
}

func discoveryProbeXML() []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope" ` +
		`xmlns:w="http://schemas.xmlsoap.org/ws/2004/08/addressing" ` +
		`xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery" ` +
		`xmlns:dn="http://www.onvif.org/ver10/network/wsdl">` +
		`<e:Header><w:MessageID>` + newUUID() + `</w:MessageID>` +
		`<w:To e:mustUnderstand="true">urn:schemas-xmlsoap-org:ws:2005:04:discovery</w:To>` +
		`<w:Action e:mustUnderstand="true">http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe</w:Action>` +
		`</e:Header><e:Body><d:Probe><d:Types>dn:NetworkVideoTransmitter</d:Types><d:Scopes/></d:Probe></e:Body></e:Envelope>`)
}

type probeMatches struct {
	ProbeMatch []struct {
		EndpointReference struct {
			Address string `xml:"Address"`
		} `xml:"EndpointReference"`
		Types  string `xml:"Types"`
		Scopes string `xml:"Scopes"`
		XAddrs string `xml:"XAddrs"`
	} `xml:"ProbeMatch"`
}

func parseProbeMatches(data []byte, remoteIP string) (DiscoveryDevice, error) {
	var env struct {
		Body struct {
			ProbeMatches probeMatches `xml:"ProbeMatches"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(data, &env); err != nil {
		return DiscoveryDevice{}, err
	}
	if len(env.Body.ProbeMatches.ProbeMatch) == 0 {
		return DiscoveryDevice{}, errors.New("нет ProbeMatch")
	}
	pm := env.Body.ProbeMatches.ProbeMatch[0]
	scopes := strings.Fields(pm.Scopes)
	d := DiscoveryDevice{
		EndpointRef: strings.TrimSpace(pm.EndpointReference.Address),
		XAddrs:      strings.Fields(pm.XAddrs),
		Address:     remoteIP,
		Scopes:      scopes,
	}
	for _, sc := range scopes {
		u, err := url.Parse(strings.Replace(sc, "onvif://", "http://", 1))
		if err != nil {
			continue
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		val := ""
		key := ""
		if len(parts) >= 2 {
			key = parts[0]
			val = parts[1]
			if dec, err := url.PathUnescape(val); err == nil {
				val = dec
			}
		}
		switch strings.ToLower(key) {
		case "name":
			if d.Name == "" {
				d.Name = val
			}
		case "hardware":
			if d.Hardware == "" {
				d.Hardware = val
			}
		case "location":
			if d.Location == "" {
				d.Location = val
			}
		}
	}
	return d, nil
}

func isPrivateIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	return v4[0] == 10 ||
		(v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31) ||
		(v4[0] == 192 && v4[1] == 168) ||
		(v4[0] == 169 && v4[1] == 254)
}

// Discover sends a WS-Discovery Probe to ONVIF NetworkVideoTransmitter devices
// on private IPv4 LAN interfaces. It does not send the probe to public WAN
// addresses.
func Discover(ctx context.Context, timeout time.Duration) ([]DiscoveryDevice, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	group := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 3702}
	probe := discoveryProbeXML()
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	type sender struct {
		conn *net.UDPConn
		ip   string
	}
	var senders []sender
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil || !isPrivateIPv4(ipNet.IP) {
				continue
			}
			conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ipNet.IP, Port: 0})
			if err != nil {
				continue
			}
			senders = append(senders, sender{conn: conn, ip: ipNet.IP.String()})
		}
	}
	if len(senders) == 0 {
		return nil, errors.New("не найдено частных IPv4-интерфейсов для ONVIF-поиска")
	}
	defer func() {
		for _, s := range senders {
			_ = s.conn.Close()
		}
	}()
	deadline := time.Now().Add(timeout)
	for _, s := range senders {
		_ = s.conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := s.conn.WriteToUDP(probe, group); err != nil {
			continue
		}
	}
	results := map[string]DiscoveryDevice{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, s := range senders {
		wg.Add(1)
		go func(s sender) {
			defer wg.Done()
			buf := make([]byte, 16*1024)
			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				remaining := time.Until(deadline)
				if remaining <= 0 {
					return
				}
				readBy := remaining
				if readBy > time.Second {
					readBy = time.Second
				}
				_ = s.conn.SetReadDeadline(time.Now().Add(readBy))
				n, remote, err := s.conn.ReadFromUDP(buf)
				if err != nil {
					if ne, ok := err.(net.Error); ok && ne.Timeout() {
						continue
					}
					return
				}
				d, err := parseProbeMatches(buf[:n], remote.IP.String())
				if err != nil || len(d.XAddrs) == 0 {
					continue
				}
				key := d.EndpointRef
				if key == "" {
					key = d.XAddrs[0]
				}
				mu.Lock()
				if prev, ok := results[key]; ok {
					prev.XAddrs = appendUnique(prev.XAddrs, d.XAddrs...)
					results[key] = prev
				} else {
					results[key] = d
				}
				mu.Unlock()
			}
		}(s)
	}
	select {
	case <-ctx.Done():
	case <-time.After(timeout):
	}
	wg.Wait()
	out := make([]DiscoveryDevice, 0, len(results))
	for _, d := range results {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Address == out[j].Address {
			return out[i].Name < out[j].Name
		}
		return out[i].Address < out[j].Address
	})
	return out, nil
}

func appendUnique(dst []string, vals ...string) []string {
	seen := map[string]bool{}
	for _, v := range dst {
		seen[v] = true
	}
	for _, v := range vals {
		if !seen[v] {
			dst = append(dst, v)
			seen[v] = true
		}
	}
	return dst
}
