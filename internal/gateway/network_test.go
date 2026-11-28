package gateway

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMixedGateway(t *testing.T) {
	for _, mode := range []string{"connect", "socks", "http"} {
		t.Run(mode, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			client.SetDeadline(time.Now().Add(2 * time.Second))
			g := Server{Token: "secret", Dial: func(ctx context.Context, dest string) (net.Conn, func(), error) {
				if dest != "example.org:80" {
					return nil, nil, fmt.Errorf("unexpected destination")
				}
				a, b := net.Pipe()
				go func() {
					defer b.Close()
					if mode == "http" {
						r, e := http.ReadRequest(bufio.NewReader(b))
						if e != nil || r.Header.Get("Proxy-Authorization") != "" {
							return
						}
						io.WriteString(b, "HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\npong")
					} else {
						v := make([]byte, 4)
						if _, e := io.ReadFull(b, v); e == nil {
							b.Write(v)
						}
					}
				}()
				return a, func() {}, nil
			}}
			go func() { defer server.Close(); g.handle(context.Background(), server) }()
			reader := bufio.NewReader(client)
			if mode == "socks" {
				client.Write([]byte{5, 1, 2})
				if b, e := read(reader, 2); e != nil || b[1] != 2 {
					t.Fatal(e)
				}
				client.Write([]byte("\x01\x07tunoryx\x06secret"))
				if b, e := read(reader, 2); e != nil || b[1] != 0 {
					t.Fatal(e)
				}
				client.Write([]byte("\x05\x01\x00\x03\x0bexample.org\x00\x50"))
				if b, e := read(reader, 10); e != nil || b[1] != 0 {
					t.Fatal(e)
				}
			} else {
				first := "CONNECT example.org:80"
				if mode == "http" {
					first = "GET http://example.org/"
				}
				fmt.Fprintf(client, "%s HTTP/1.1\r\nHost: example.org:80\r\nProxy-Authorization: Basic %s\r\n\r\n", first, base64.StdEncoding.EncodeToString([]byte("tunoryx:secret")))
				line, e := reader.ReadString('\n')
				if e != nil || !strings.Contains(line, "200") {
					t.Fatal(line, e)
				}
				for {
					line, e = reader.ReadString('\n')
					if e != nil {
						t.Fatal(e)
					}
					if line == "\r\n" {
						break
					}
				}
			}
			want := "pong"
			if mode != "http" {
				io.WriteString(client, "ping")
				want = "ping"
			}
			b, e := read(reader, 4)
			if e != nil || string(b) != want {
				t.Fatal(string(b), e)
			}
		})
	}
}
