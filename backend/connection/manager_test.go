package connection

import (
	"context"
	"net"
	"testing"
	"time"
)

type flakyListener struct {
	net.Listener
	failed bool
}

type tempErr struct{}

func (tempErr) Error() string   { return "too many open files" }
func (tempErr) Timeout() bool   { return false }
func (tempErr) Temporary() bool { return true }

func (f *flakyListener) Accept() (net.Conn, error) {
	if !f.failed {
		f.failed = true
		return nil, tempErr{}
	}
	return f.Listener.Accept()
}

func TestAcceptLoopSurvivesTransientErrors(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	m.listener.listener = &flakyListener{Listener: ln}
	got := make(chan struct{}, 1)
	m.OnNewSession(func(s *Session) { got <- struct{}{} })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.acceptLoop(ctx)
	defer ln.Close()

	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("listener stopped accepting after one transient error")
	}
}

func TestClosedSessionsAreForgotten(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	m.listener.listener = ln
	m.OnNewSession(func(s *Session) { _ = s.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.acceptLoop(ctx)
	defer ln.Close()

	for i := 0; i < 5; i++ {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
	}
	sess, err := m.Connect(ctx, net.ParseIP("127.0.0.1"), ln.Addr().(*net.TCPAddr).Port, 0)
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		m.mu.RLock()
		n := len(m.sessions)
		m.mu.RUnlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d closed sessions still tracked", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
