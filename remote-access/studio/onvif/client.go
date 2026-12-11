package onvif

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// ErrUnauthorized means the camera rejected the user name or password.
var ErrUnauthorized = errors.New("usuário ou senha da câmera incorretos")

// Stream is one video profile of a camera.
type Stream struct {
	Profile string `json:"profile"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	URI     string `json:"uri"` // RTSP URI with credentials included
}

// CameraInfo is what Frigate needs to record a camera.
type CameraInfo struct {
	Manufacturer string   `json:"manufacturer"`
	Model        string   `json:"model"`
	Streams      []Stream `json:"streams"` // sorted largest first
}

// Client talks to one camera's ONVIF services.
type Client struct {
	DeviceURL string
	Username  string
	Password  string
	HTTP      *http.Client
	now       func() time.Time
	// clockOffset is camera time minus local time. Many cameras reject
	// the login when their clock differs from ours, so we sign with theirs.
	clockOffset time.Duration
}

// NewClient returns a client with sane timeouts for a LAN camera.
func NewClient(deviceURL, username, password string) *Client {
	return &Client{
		DeviceURL: deviceURL,
		Username:  username,
		Password:  password,
		HTTP:      &http.Client{Timeout: 6 * time.Second},
		now:       time.Now,
	}
}

// securityHeader builds a WS-Security UsernameToken with password digest:
// Base64(SHA1(nonce + created + password)).
func securityHeader(username, password string, now time.Time, nonce []byte) string {
	if username == "" {
		return ""
	}
	created := now.UTC().Format("2006-01-02T15:04:05.000Z")
	h := sha1.New()
	h.Write(nonce)
	h.Write([]byte(created))
	h.Write([]byte(password))
	digest := base64.StdEncoding.EncodeToString(h.Sum(nil))
	var user bytes.Buffer
	_ = xml.EscapeText(&user, []byte(username))
	return `<s:Header><Security s:mustUnderstand="1" xmlns="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd">` +
		`<UsernameToken><Username>` + user.String() + `</Username>` +
		`<Password Type="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-username-token-profile-1.0#PasswordDigest">` + digest + `</Password>` +
		`<Nonce EncodingType="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-soap-message-security-1.0#Base64Binary">` + base64.StdEncoding.EncodeToString(nonce) + `</Nonce>` +
		`<Created xmlns="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd">` + created + `</Created>` +
		`</UsernameToken></Security></s:Header>`
}

func (c *Client) call(ctx context.Context, endpoint, body string, out any) error {
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	envelope := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema">` +
		securityHeader(c.Username, c.Password, c.now().Add(c.clockOffset), nonce) +
		`<s:Body>` + body + `</s:Body></s:Envelope>`

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(envelope))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/soap+xml; charset=utf-8")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("câmera não respondeu: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}

	if resp.StatusCode == http.StatusUnauthorized || isAuthFault(data) {
		return ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("câmera respondeu HTTP %d", resp.StatusCode)
	}
	return xml.Unmarshal(data, out)
}

func isAuthFault(data []byte) bool {
	s := string(data)
	return strings.Contains(s, "NotAuthorized") || strings.Contains(s, "FailedAuthentication") ||
		strings.Contains(s, "Sender not Authorized")
}

type systemTimeResp struct {
	UTC struct {
		Year   int `xml:"Date>Year"`
		Month  int `xml:"Date>Month"`
		Day    int `xml:"Date>Day"`
		Hour   int `xml:"Time>Hour"`
		Minute int `xml:"Time>Minute"`
		Second int `xml:"Time>Second"`
	} `xml:"Body>GetSystemDateAndTimeResponse>SystemDateAndTime>UTCDateTime"`
}

// syncClock reads the camera's clock (no login needed) to sign requests
// with the camera's notion of the current time.
func (c *Client) syncClock(ctx context.Context) {
	user, pass := c.Username, c.Password
	c.Username, c.Password = "", ""
	defer func() { c.Username, c.Password = user, pass }()

	var st systemTimeResp
	if err := c.call(ctx, c.DeviceURL, `<tds:GetSystemDateAndTime/>`, &st); err != nil || st.UTC.Year < 2000 {
		return
	}
	camera := time.Date(st.UTC.Year, time.Month(st.UTC.Month), st.UTC.Day, st.UTC.Hour, st.UTC.Minute, st.UTC.Second, 0, time.UTC)
	c.clockOffset = camera.Sub(c.now())
}

type deviceInfoResp struct {
	Manufacturer string `xml:"Body>GetDeviceInformationResponse>Manufacturer"`
	Model        string `xml:"Body>GetDeviceInformationResponse>Model"`
}

type capabilitiesResp struct {
	MediaXAddr string `xml:"Body>GetCapabilitiesResponse>Capabilities>Media>XAddr"`
}

type profilesResp struct {
	Profiles []struct {
		Token   string `xml:"token,attr"`
		Name    string `xml:"Name"`
		Encoder struct {
			Width  int `xml:"Resolution>Width"`
			Height int `xml:"Resolution>Height"`
		} `xml:"VideoEncoderConfiguration"`
	} `xml:"Body>GetProfilesResponse>Profiles"`
}

type streamURIResp struct {
	URI string `xml:"Body>GetStreamUriResponse>MediaUri>Uri"`
}

// Inspect reads the camera model and its RTSP streams.
func (c *Client) Inspect(ctx context.Context) (*CameraInfo, error) {
	info := &CameraInfo{}
	c.syncClock(ctx)

	var di deviceInfoResp
	if err := c.call(ctx, c.DeviceURL, `<tds:GetDeviceInformation/>`, &di); err != nil {
		return nil, err
	}
	info.Manufacturer, info.Model = strings.TrimSpace(di.Manufacturer), strings.TrimSpace(di.Model)

	mediaURL := c.DeviceURL
	var caps capabilitiesResp
	if err := c.call(ctx, c.DeviceURL, `<tds:GetCapabilities><tds:Category>Media</tds:Category></tds:GetCapabilities>`, &caps); err == nil && caps.MediaXAddr != "" {
		mediaURL = sameHost(c.DeviceURL, caps.MediaXAddr)
	}

	var profiles profilesResp
	if err := c.call(ctx, mediaURL, `<trt:GetProfiles/>`, &profiles); err != nil {
		return nil, err
	}

	for _, p := range profiles.Profiles {
		var su streamURIResp
		body := `<trt:GetStreamUri><trt:StreamSetup><tt:Stream>RTP-Unicast</tt:Stream><tt:Transport><tt:Protocol>RTSP</tt:Protocol></tt:Transport></trt:StreamSetup><trt:ProfileToken>` +
			xmlEscape(p.Token) + `</trt:ProfileToken></trt:GetStreamUri>`
		if err := c.call(ctx, mediaURL, body, &su); err != nil || su.URI == "" {
			continue
		}
		uri := sameHost(c.DeviceURL, strings.TrimSpace(su.URI))
		if streamMissing(ctx, uri) {
			continue
		}
		info.Streams = append(info.Streams, Stream{
			Profile: firstNonEmpty(p.Name, p.Token),
			Width:   p.Encoder.Width,
			Height:  p.Encoder.Height,
			URI:     WithCredentials(uri, c.Username, c.Password),
		})
	}
	if len(info.Streams) == 0 {
		return nil, errors.New("a câmera não informou nenhum endereço de vídeo RTSP")
	}
	sort.SliceStable(info.Streams, func(i, j int) bool {
		return info.Streams[i].Width*info.Streams[i].Height > info.Streams[j].Width*info.Streams[j].Height
	})
	return info, nil
}

// sameHost fixes service URLs that some cameras report with an internal or
// wrong IP by forcing the host the device was reached on.
func sameHost(deviceURL, reported string) string {
	d, err1 := url.Parse(deviceURL)
	r, err2 := url.Parse(reported)
	if err1 != nil || err2 != nil || r.Hostname() == d.Hostname() {
		return reported
	}
	if port := r.Port(); port != "" {
		r.Host = d.Hostname() + ":" + port
	} else {
		r.Host = d.Hostname()
	}
	return r.String()
}

// WithCredentials puts user and password into an RTSP URI.
func WithCredentials(uri, username, password string) string {
	u, err := url.Parse(uri)
	if err != nil || username == "" {
		return uri
	}
	u.User = url.UserPassword(username, password)
	return u.String()
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
