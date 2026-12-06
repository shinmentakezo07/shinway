package api

import (
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

type testMuxConn struct {
	closed atomic.Bool
}

func (c *testMuxConn) Read([]byte) (int, error)        { return 0, io.EOF }
func (c *testMuxConn) Write(p []byte) (int, error)     { return len(p), nil }
func (c *testMuxConn) Close() error                    { c.closed.Store(true); return nil }
func (c *testMuxConn) LocalAddr() net.Addr             { return &net.TCPAddr{} }
func (c *testMuxConn) RemoteAddr() net.Addr            { return &net.TCPAddr{} }
func (c *testMuxConn) SetDeadline(time.Time) error     { return nil }
func (c *testMuxConn) SetReadDeadline(time.Time) error { return nil }
func (c *testMuxConn) SetWriteDeadline(time.Time) error {
	return nil
}

func TestMuxListenerCloseDrainsQueuedConnections(t *testing.T) {
	listener := newMuxListener(&net.TCPAddr{}, 4)
	conn := &testMuxConn{}
	if errPut := listener.Put(conn); errPut != nil {
		t.Fatalf("Put() error = %v", errPut)
	}
	if errClose := listener.Close(); errClose != nil {
		t.Fatalf("Close() error = %v", errClose)
	}
	if !conn.closed.Load() {
		t.Fatal("Close() did not close a queued connection")
	}
	if errPut := listener.Put(&testMuxConn{}); errPut == nil {
		t.Fatal("Put() after Close() error = nil, want ErrClosed")
	}
}
