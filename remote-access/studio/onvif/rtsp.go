package onvif

import (
	"bufio"
	"context"
	"net"
	"net/url"
	"strings"
	"time"
)

// streamMissing reports whether the camera answers an RTSP DESCRIBE for
// uri with 404. Some cameras (XMeye/iCSee) list ONVIF profiles whose
// stream does not exist; adding those makes Frigate fail in a loop.
// Any other outcome (401, 200, timeout) is treated as "maybe fine".
func streamMissing(ctx context.Context, uri string) bool {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "rtsp" {
		return false
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "554")
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(4 * time.Second))

	u.User = nil
	req := "DESCRIBE " + u.String() + " RTSP/1.0\r\nCSeq: 1\r\nAccept: application/sdp\r\nUser-Agent: ComodoroStudio\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		return false
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return false
	}
	fields := strings.Fields(line)
	return len(fields) >= 2 && fields[1] == "404"
}
