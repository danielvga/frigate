package onvif

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func soap(body string) string {
	return `<?xml version="1.0"?><SOAP-ENV:Envelope xmlns:SOAP-ENV="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><SOAP-ENV:Body>` + body + `</SOAP-ENV:Body></SOAP-ENV:Envelope>`
}

var (
	reNonce   = regexp.MustCompile(`<Nonce[^>]*>([^<]+)</Nonce>`)
	reCreated = regexp.MustCompile(`<Created[^>]*>([^<]+)</Created>`)
	reDigest  = regexp.MustCompile(`<Password[^>]*>([^<]+)</Password>`)
)

// validDigest checks the WS-Security digest the way a camera does.
func validDigest(req, password string) bool {
	n, c, d := reNonce.FindStringSubmatch(req), reCreated.FindStringSubmatch(req), reDigest.FindStringSubmatch(req)
	if n == nil || c == nil || d == nil {
		return false
	}
	nonce, _ := base64.StdEncoding.DecodeString(n[1])
	h := sha1.New()
	h.Write(nonce)
	h.Write([]byte(c[1]))
	h.Write([]byte(password))
	return base64.StdEncoding.EncodeToString(h.Sum(nil)) == d[1]
}

func fakeCamera(t *testing.T, password string, cameraTime time.Time) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		req := string(raw)
		if strings.Contains(req, "GetSystemDateAndTime") {
			ct := cameraTime.UTC()
			io.WriteString(w, soap(`<tds:GetSystemDateAndTimeResponse><tds:SystemDateAndTime><tt:UTCDateTime><tt:Time><tt:Hour>`+itoa(ct.Hour())+`</tt:Hour><tt:Minute>`+itoa(ct.Minute())+`</tt:Minute><tt:Second>`+itoa(ct.Second())+`</tt:Second></tt:Time><tt:Date><tt:Year>`+itoa(ct.Year())+`</tt:Year><tt:Month>`+itoa(int(ct.Month()))+`</tt:Month><tt:Day>`+itoa(ct.Day())+`</tt:Day></tt:Date></tt:UTCDateTime></tds:SystemDateAndTime></tds:GetSystemDateAndTimeResponse>`))
			return
		}
		if !validDigest(req, password) {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, soap(`<SOAP-ENV:Fault><SOAP-ENV:Code><SOAP-ENV:Subcode><SOAP-ENV:Value>ter:NotAuthorized</SOAP-ENV:Value></SOAP-ENV:Subcode></SOAP-ENV:Code></SOAP-ENV:Fault>`))
			return
		}
		// Reject requests signed with a clock far from the camera's.
		created, _ := time.Parse("2006-01-02T15:04:05.000Z", reCreated.FindStringSubmatch(req)[1])
		if d := created.Sub(cameraTime); d > time.Minute || d < -time.Minute {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, soap(`<SOAP-ENV:Fault><SOAP-ENV:Code><SOAP-ENV:Subcode><SOAP-ENV:Value>ter:NotAuthorized</SOAP-ENV:Value></SOAP-ENV:Subcode></SOAP-ENV:Code></SOAP-ENV:Fault>`))
			return
		}
		switch {
		case strings.Contains(req, "GetDeviceInformation"):
			io.WriteString(w, soap(`<tds:GetDeviceInformationResponse><tds:Manufacturer>Intelbras</tds:Manufacturer><tds:Model>VIP 1230</tds:Model></tds:GetDeviceInformationResponse>`))
		case strings.Contains(req, "GetCapabilities"):
			// Report the media service on a wrong IP, as some cameras do.
			io.WriteString(w, soap(`<tds:GetCapabilitiesResponse><tds:Capabilities><tt:Media><tt:XAddr>http://10.99.99.99:`+port(srv.URL)+`/onvif/media</tt:XAddr></tt:Media></tds:Capabilities></tds:GetCapabilitiesResponse>`))
		case strings.Contains(req, "GetProfiles"):
			if r.URL.Path != "/onvif/media" {
				t.Errorf("GetProfiles sent to %s", r.URL.Path)
			}
			io.WriteString(w, soap(`<trt:GetProfilesResponse><trt:Profiles token="sub"><tt:Name>Sub</tt:Name><tt:VideoEncoderConfiguration><tt:Resolution><tt:Width>640</tt:Width><tt:Height>360</tt:Height></tt:Resolution></tt:VideoEncoderConfiguration></trt:Profiles><trt:Profiles token="main"><tt:Name>Main</tt:Name><tt:VideoEncoderConfiguration><tt:Resolution><tt:Width>1920</tt:Width><tt:Height>1080</tt:Height></tt:Resolution></tt:VideoEncoderConfiguration></trt:Profiles></trt:GetProfilesResponse>`))
		case strings.Contains(req, "GetStreamUri"):
			sub := "1"
			if strings.Contains(req, ">sub<") {
				sub = "2"
			}
			io.WriteString(w, soap(`<trt:GetStreamUriResponse><trt:MediaUri><tt:Uri>rtsp://192.168.1.50:554/cam/realmonitor?channel=1&amp;subtype=`+sub+`</tt:Uri></trt:MediaUri></trt:GetStreamUriResponse>`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	return srv
}

func itoa(i int) string { return strconv.Itoa(i) }

func port(u string) string { return u[strings.LastIndex(u, ":")+1:] }

func TestInspect(t *testing.T) {
	srv := fakeCamera(t, "s3nh@!", time.Now())
	defer srv.Close()

	info, err := NewClient(srv.URL+"/onvif/device_service", "admin", "s3nh@!").Inspect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Manufacturer != "Intelbras" || info.Model != "VIP 1230" {
		t.Fatalf("model: %+v", info)
	}
	if len(info.Streams) != 2 || info.Streams[0].Width != 1920 {
		t.Fatalf("streams not sorted largest first: %+v", info.Streams)
	}
	// Host is forced to the camera's address, credentials are encoded.
	want := "rtsp://admin:s3nh%40%21@127.0.0.1:554/cam/realmonitor?channel=1&subtype=1"
	if info.Streams[0].URI != want {
		t.Fatalf("uri = %s, want %s", info.Streams[0].URI, want)
	}
}

func TestInspectWithCameraClockOff(t *testing.T) {
	srv := fakeCamera(t, "pw", time.Now().Add(-3*time.Hour))
	defer srv.Close()
	if _, err := NewClient(srv.URL+"/onvif/device_service", "admin", "pw").Inspect(context.Background()); err != nil {
		t.Fatalf("clock offset not applied: %v", err)
	}
}

func TestInspectWrongPassword(t *testing.T) {
	srv := fakeCamera(t, "right", time.Now())
	defer srv.Close()
	_, err := NewClient(srv.URL+"/onvif/device_service", "admin", "wrong").Inspect(context.Background())
	if err != ErrUnauthorized {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}

func TestParseProbeMatch(t *testing.T) {
	data := `<?xml version="1.0"?><SOAP-ENV:Envelope xmlns:SOAP-ENV="http://www.w3.org/2003/05/soap-envelope" xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery"><SOAP-ENV:Body><d:ProbeMatches><d:ProbeMatch><d:Scopes>onvif://www.onvif.org/type/video_encoder onvif://www.onvif.org/name/IPC%20Entrada onvif://www.onvif.org/hardware/VIP-1230</d:Scopes><d:XAddrs>http://192.168.1.50/onvif/device_service http://[fe80::1]/onvif/device_service</d:XAddrs></d:ProbeMatch></d:ProbeMatches></SOAP-ENV:Body></SOAP-ENV:Envelope>`
	xaddrs, name, hw, err := parseProbeMatch([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(xaddrs) != 2 || name != "IPC Entrada" || hw != "VIP-1230" {
		t.Fatalf("got %v %q %q", xaddrs, name, hw)
	}
	d := Device{IP: "192.168.1.50", XAddrs: []string{"http://[fe80::1]/x", "http://192.168.1.50/onvif/device_service"}}
	if d.PreferredXAddr() != "http://192.168.1.50/onvif/device_service" {
		t.Fatal(d.PreferredXAddr())
	}
}
