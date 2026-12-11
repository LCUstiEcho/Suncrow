package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"
)

// UpstreamRelay is the task-network side of a tunnel-bound egress path. It
// accepts the worker's HTTP/SOCKS proxy protocol bytes and forwards them
// unchanged to the worker bridge or panel-local front door. The upstream
// performs authentication and scope enforcement.
type UpstreamRelay struct {
	Upstream string
	Allowed  []netip.Prefix
	Timeout  time.Duration
	// Token, when set, is written as a one-line prelude before relaying any
	// proxy bytes. Worker bridges require it; the panel-local front door
	// authenticates inside the proxy protocol instead and leaves it empty.
	Token string
}

// NewUpstreamRelay validates an upstream host:port and the task subnet that is
// allowed to use it. An empty allowlist is refused: a relay reachable from the
// shared egress network must never be an open proxy.
func NewUpstreamRelay(upstream string, allowed []string) (*UpstreamRelay, error) {
	upstream = strings.TrimSpace(upstream)
	host, port, err := net.SplitHostPort(upstream)
	if err != nil || strings.TrimSpace(host) == "" {
		return nil, fmt.Errorf("upstream relay address must be host:port: %w", err)
	}
	if n, err := net.LookupPort("tcp", port); err != nil || n <= 0 || n > 65535 {
		return nil, errors.New("upstream relay port is invalid")
	}
	var prefixes []netip.Prefix
	for _, raw := range allowed {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		pfx, err := netip.ParsePrefix(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid allowed source %q: %w", raw, err)
		}
		prefixes = append(prefixes, pfx.Masked())
	}
	if len(prefixes) == 0 {
		return nil, errors.New("upstream relay requires at least one allowed source subnet")
	}
	return &UpstreamRelay{
		Upstream: net.JoinHostPort(host, port),
		Allowed:  prefixes,
		Timeout:  10 * time.Second,
	}, nil
}

// ListenAndServe accepts on both the HTTP-proxy and SOCKS-proxy ports. Both
// listeners use the same raw relay because the upstream parses the protocol.
func (r *UpstreamRelay) ListenAndServe(ctx context.Context, httpAddr, socksAddr string) error {
	if r == nil || r.Upstream == "" {
		return errors.New("upstream relay is not configured")
	}
	hln, err := net.Listen("tcp", httpAddr)
	if err != nil {
		return fmt.Errorf("listen relay http %s: %w", httpAddr, err)
	}
	defer hln.Close()
	var sln net.Listener
	if strings.TrimSpace(socksAddr) != "" {
		sln, err = net.Listen("tcp", socksAddr)
		if err != nil {
			return fmt.Errorf("listen relay socks %s: %w", socksAddr, err)
		}
		defer sln.Close()
	}
	errCh := make(chan error, 2)
	go func() { errCh <- r.serve(ctx, hln) }()
	if sln != nil {
		go func() { errCh <- r.serve(ctx, sln) }()
	}
	select {
	case <-ctx.Done():
		_ = hln.Close()
		if sln != nil {
			_ = sln.Close()
		}
		return nil
	case err := <-errCh:
		_ = hln.Close()
		if sln != nil {
			_ = sln.Close()
		}
		return err
	}
}

func (r *UpstreamRelay) serve(ctx context.Context, ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go r.serveConn(conn)
	}
}

func (r *UpstreamRelay) serveConn(client net.Conn) {
	defer client.Close()
	if !r.allowedRemote(client.RemoteAddr()) {
		return
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	d := net.Dialer{Timeout: timeout}
	upstream, err := d.Dial("tcp", r.Upstream)
	if err != nil {
		return
	}
	defer upstream.Close()
	if r.Token != "" {
		_ = upstream.SetWriteDeadline(time.Now().Add(timeout))
		if _, err := upstream.Write(EncodeBridgeAuth(r.Token)); err != nil {
			return
		}
		_ = upstream.SetWriteDeadline(time.Time{})
	}
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstream, client)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(client, upstream)
		if tc, ok := client.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	<-done
	_ = client.Close()
	_ = upstream.Close()
	<-done
}

func (r *UpstreamRelay) allowedRemote(addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || tcp.IP == nil {
		return false
	}
	ip, ok := netip.AddrFromSlice(tcp.IP)
	if !ok {
		return false
	}
	ip = ip.Unmap()
	for _, pfx := range r.Allowed {
		if pfx.Contains(ip) {
			return true
		}
	}
	return false
}
