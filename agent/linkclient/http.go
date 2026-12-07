package linkclient

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/LCUstiEcho/suncrow/link"
)

// serveRunnerHTTPStreams lets the panel call the worker's existing runner HTTP
// API over the authenticated link. The worker never opens a second inbound
// listener; every request arrives on a yamux stream opened by the panel.
func serveRunnerHTTPStreams(
	ctx context.Context, session *yamux.Session, identity *Identity, handler http.Handler,
) {
	if handler == nil || identity.ExecutionMode != "worker" {
		return
	}
	limit := runnerHTTPStreamLimit(identity.Capacity)
	slots := make(chan struct{}, limit)
	errorLog := log.New(io.Discard, "", 0)
	for {
		stream, err := session.AcceptStream()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = stream.Close()
			continue
		}
		go func(stream net.Conn) {
			defer func() {
				<-slots
				_ = stream.Close()
			}()
			_ = stream.SetReadDeadline(time.Now().Add(link.DefaultHandshakeTimeout))
			header, err := link.ReadStreamHeader(stream)
			if err != nil {
				log.Printf("[agent] runner stream header: %v", err)
				return
			}
			if header.Kind != link.StreamKindHTTP {
				log.Printf("[agent] unexpected runner stream kind %d", header.Kind)
				return
			}
			_ = stream.SetReadDeadline(time.Time{})
			server := &http.Server{Handler: handler, ErrorLog: errorLog}
			_ = server.Serve(newSingleConnListener(stream))
		}(stream)
	}
}

// runnerHTTPStreamLimit caps concurrent panel-to-worker HTTP streams. Runner
// capacity counts tasks (often 1), not API concurrency: a long-running exec
// must not starve health, kill, delete or workspace calls on the same worker.
func runnerHTTPStreamLimit(capacity int) int {
	if capacity < 1 {
		capacity = 1
	}
	limit := capacity * 4
	if limit < 16 {
		limit = 16
	}
	if limit > 128 {
		limit = 128
	}
	return limit
}

// singleConnListener feeds exactly one accepted connection to http.Server.
// The runner API is request/response over a private stream, so keep-alive
// reuse is deliberately left to the caller's transport.
type singleConnListener struct {
	conn     net.Conn
	once     sync.Once
	accepted chan struct{}
	closed   chan struct{}
}

type closeNotifyConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func (c *closeNotifyConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func newSingleConnListener(conn net.Conn) *singleConnListener {
	notify := &closeNotifyConn{Conn: conn, closed: make(chan struct{})}
	return &singleConnListener{
		conn: notify, accepted: make(chan struct{}), closed: notify.closed,
	}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	select {
	case <-l.accepted:
		<-l.closed
		return nil, net.ErrClosed
	default:
		l.once.Do(func() { close(l.accepted) })
		return l.conn, nil
	}
}

func (l *singleConnListener) Close() error {
	if l.closed != nil {
		select {
		case <-l.closed:
		default:
			close(l.closed)
		}
	}
	if l.conn == nil {
		return nil
	}
	return nil
}

func (l *singleConnListener) Addr() net.Addr {
	if l.conn == nil {
		return &net.TCPAddr{}
	}
	return l.conn.LocalAddr()
}
