package executor

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestZenDialContextForProxyKeepsDomainOnSocks5(t *testing.T) {
	ln, errListen := net.Listen("tcp4", "127.0.0.1:0")
	if errListen != nil {
		t.Fatalf("listen: %v", errListen)
	}
	defer ln.Close()

	type result struct {
		atyp byte
		host string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			ch <- result{err: err}
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		var head [2]byte
		if _, err = io.ReadFull(conn, head[:]); err != nil {
			ch <- result{err: err}
			return
		}
		methods := make([]byte, int(head[1]))
		if _, err = io.ReadFull(conn, methods); err != nil {
			ch <- result{err: err}
			return
		}
		if _, err = conn.Write([]byte{0x05, 0x00}); err != nil {
			ch <- result{err: err}
			return
		}
		var fixed [4]byte
		if _, err = io.ReadFull(conn, fixed[:]); err != nil {
			ch <- result{err: err}
			return
		}
		atyp := fixed[3]
		host := ""
		if atyp == 0x03 {
			var nbuf [1]byte
			if _, err = io.ReadFull(conn, nbuf[:]); err != nil {
				ch <- result{err: err}
				return
			}
			hb := make([]byte, int(nbuf[0]))
			if _, err = io.ReadFull(conn, hb); err != nil {
				ch <- result{err: err}
				return
			}
			host = string(hb)
			if _, err = io.ReadFull(conn, make([]byte, 2)); err != nil {
				ch <- result{err: err}
				return
			}
		} else if atyp == 0x04 {
			ipb := make([]byte, 18)
			if _, err = io.ReadFull(conn, ipb); err != nil {
				ch <- result{err: err}
				return
			}
			host = net.IP(ipb[:16]).String()
		}
		if _, err = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 80}); err != nil {
			ch <- result{err: err}
			return
		}
		ch <- result{atyp: atyp, host: host}
		// Keep the connection open until the client closes it.
		_, _ = conn.Read(make([]byte, 1))
	}()

	dialCtx, errDial := zenDialContextForProxy("socks5://"+ln.Addr().String(), true)
	if errDial != nil {
		t.Fatalf("dialContext build: %v", errDial)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, errConn := dialCtx(ctx, "tcp", "opencode.ai:443")
	if errConn != nil {
		t.Fatalf("dial: %v", errConn)
	}
	conn.Close()

	r := <-ch
	if r.err != nil {
		t.Fatalf("server read: %v", r.err)
	}
	if r.atyp != 0x03 || r.host != "opencode.ai" {
		t.Fatalf("CONNECT target atyp=%#x host=%q, want domain opencode.ai", r.atyp, r.host)
	}
}
