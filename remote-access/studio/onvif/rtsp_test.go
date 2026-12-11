package onvif

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
)

// fakeRTSP answers 404 for paths containing "stream=2" and 401 otherwise.
func fakeRTSP(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				if strings.Contains(line, "stream=2") {
					c.Write([]byte("RTSP/1.0 404 Stream Not Found\r\nCSeq: 1\r\n\r\n"))
				} else {
					c.Write([]byte("RTSP/1.0 401 Unauthorized\r\nCSeq: 1\r\n\r\n"))
				}
			}(c)
		}
	}()
	return ln.Addr().String()
}

func TestStreamMissing(t *testing.T) {
	addr := fakeRTSP(t)
	ctx := context.Background()
	if !streamMissing(ctx, "rtsp://admin:pw@"+addr+"/user=admin&channel=1&stream=2.sdp") {
		t.Fatal("404 stream not detected")
	}
	if streamMissing(ctx, "rtsp://admin:pw@"+addr+"/user=admin&channel=1&stream=1.sdp") {
		t.Fatal("valid stream flagged")
	}
	// Unreachable camera: do not drop the stream, let the user decide.
	if streamMissing(ctx, "rtsp://127.0.0.1:1/x") {
		t.Fatal("unreachable host flagged as missing")
	}
}
