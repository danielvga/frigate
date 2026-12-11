// Package onvif finds IP cameras on the local network and reads their
// RTSP stream addresses using a minimal ONVIF client (stdlib only).
package onvif

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Device is a camera that answered the WS-Discovery probe.
type Device struct {
	IP       string   `json:"ip"`
	XAddrs   []string `json:"xaddrs"`
	Name     string   `json:"name"`
	Hardware string   `json:"hardware"`
}

var multicastAddr = &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 3702}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:])
}

func probeMessage() []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope" xmlns:w="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery" xmlns:dn="http://www.onvif.org/ver10/network/wsdl">
<e:Header><w:MessageID>uuid:` + newUUID() + `</w:MessageID><w:To e:mustUnderstand="true">urn:schemas-xmlsoap-org:ws:2005:04:discovery</w:To><w:Action e:mustUnderstand="true">http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe</w:Action></e:Header>
<e:Body><d:Probe><d:Types>dn:NetworkVideoTransmitter</d:Types></d:Probe></e:Body></e:Envelope>`)
}

type probeMatches struct {
	Matches []struct {
		XAddrs string `xml:"XAddrs"`
		Scopes string `xml:"Scopes"`
	} `xml:"Body>ProbeMatches>ProbeMatch"`
}

// parseProbeMatch extracts service addresses and descriptive scopes from a
// ProbeMatches response.
func parseProbeMatch(data []byte) (xaddrs []string, name, hardware string, err error) {
	var pm probeMatches
	if err = xml.Unmarshal(data, &pm); err != nil {
		return nil, "", "", err
	}
	for _, m := range pm.Matches {
		xaddrs = append(xaddrs, strings.Fields(m.XAddrs)...)
		for _, scope := range strings.Fields(m.Scopes) {
			switch {
			case strings.HasPrefix(scope, "onvif://www.onvif.org/name/"):
				name, _ = url.PathUnescape(strings.TrimPrefix(scope, "onvif://www.onvif.org/name/"))
			case strings.HasPrefix(scope, "onvif://www.onvif.org/hardware/"):
				hardware, _ = url.PathUnescape(strings.TrimPrefix(scope, "onvif://www.onvif.org/hardware/"))
			}
		}
	}
	return xaddrs, name, hardware, nil
}

// localIPv4s lists the IPv4 addresses of active, non-loopback interfaces.
func localIPv4s() []net.IP {
	var ips []net.IP
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagMulticast == 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok {
				if ip4 := ipnet.IP.To4(); ip4 != nil {
					ips = append(ips, ip4)
				}
			}
		}
	}
	return ips
}

// Discover sends a WS-Discovery probe from every local interface and
// collects answers until the timeout.
func Discover(ctx context.Context, timeout time.Duration) ([]Device, error) {
	ips := localIPv4s()
	if len(ips) == 0 {
		ips = []net.IP{net.IPv4zero}
	}

	var (
		mu      sync.Mutex
		found   = map[string]Device{}
		wg      sync.WaitGroup
		lastErr error
	)
	deadline := time.Now().Add(timeout)
	msg := probeMessage()

	for _, ip := range ips {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
		if err != nil {
			lastErr = err
			continue
		}
		wg.Add(1)
		go func(conn *net.UDPConn) {
			defer wg.Done()
			defer conn.Close()
			_ = conn.SetDeadline(deadline)
			// Send twice: UDP multicast is lossy on busy Wi-Fi.
			for i := 0; i < 2; i++ {
				if _, err := conn.WriteToUDP(msg, multicastAddr); err != nil {
					return
				}
			}
			buf := make([]byte, 64*1024)
			for ctx.Err() == nil {
				n, from, err := conn.ReadFromUDP(buf)
				if err != nil {
					return
				}
				xaddrs, name, hw, err := parseProbeMatch(buf[:n])
				if err != nil || len(xaddrs) == 0 {
					continue
				}
				d := Device{IP: from.IP.String(), XAddrs: xaddrs, Name: name, Hardware: hw}
				mu.Lock()
				found[d.IP] = d
				mu.Unlock()
			}
		}(conn)
	}
	wg.Wait()

	devices := make([]Device, 0, len(found))
	for _, d := range found {
		devices = append(devices, d)
	}
	sort.Slice(devices, func(i, j int) bool { return ipLess(devices[i].IP, devices[j].IP) })
	if len(devices) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return devices, nil
}

func ipLess(a, b string) bool {
	ia, ib := net.ParseIP(a).To4(), net.ParseIP(b).To4()
	if ia == nil || ib == nil {
		return a < b
	}
	for i := 0; i < 4; i++ {
		if ia[i] != ib[i] {
			return ia[i] < ib[i]
		}
	}
	return false
}

// PreferredXAddr picks the device service URL that uses the camera's IP.
func (d Device) PreferredXAddr() string {
	for _, x := range d.XAddrs {
		if u, err := url.Parse(x); err == nil && u.Hostname() == d.IP {
			return x
		}
	}
	if len(d.XAddrs) > 0 {
		return d.XAddrs[0]
	}
	return "http://" + d.IP + "/onvif/device_service"
}
