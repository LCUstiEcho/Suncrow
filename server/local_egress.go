package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/LCUstiEcho/suncrow/db"
)

// LocalEgressConfig exposes the panel-local worker's authenticated proxy
// front door. The listener is separate from the operator HTTP API; the local
// runner's per-task relay sidecar reaches it over an internal Docker network.
type LocalEgressConfig struct {
	Listen     string // e.g. 0.0.0.0:8790; empty disables the local tunnel path
	Advertise  string // host:port the local runner container uses, e.g. suncrow:8790
	DockerNet  string // Docker network shared by the panel and runner, e.g. runner-net
	MaxStreams int    // optional extra connection cap; reservation capacity still applies
}

// WithLocalEgress configures the panel-local worker's tunnel front door.
func WithLocalEgress(cfg LocalEgressConfig) Option {
	return func(s *Server) { s.localEgressCfg = cfg }
}

type localEgressEntry struct {
	reservationID string
	token         string
	expiresAt     time.Time
}

type localEgressGateway struct {
	s         *Server
	cfg       LocalEgressConfig
	ln        net.Listener
	startErr  error
	slots     chan struct{}
	startOnce sync.Once

	mu    sync.RWMutex
	tasks map[int64]localEgressEntry
}

func newLocalEgressGateway(s *Server, cfg LocalEgressConfig) *localEgressGateway {
	if strings.TrimSpace(cfg.Listen) == "" {
		return nil
	}
	if cfg.MaxStreams <= 0 {
		cfg.MaxStreams = 128
	}
	return &localEgressGateway{
		s: s, cfg: cfg, slots: make(chan struct{}, cfg.MaxStreams),
		tasks: map[int64]localEgressEntry{},
	}
}

func (g *localEgressGateway) start() {
	if g == nil {
		return
	}
	g.startOnce.Do(func() {
		if _, _, err := net.SplitHostPort(strings.TrimSpace(g.cfg.Listen)); err != nil {
			g.startErr = fmt.Errorf("local egress listen address: %w", err)
			return
		}
		if _, _, err := net.SplitHostPort(strings.TrimSpace(g.cfg.Advertise)); err != nil {
			g.startErr = fmt.Errorf("local egress advertise address must be host:port: %w", err)
			return
		}
		ln, err := net.Listen("tcp", g.cfg.Listen)
		if err != nil {
			g.startErr = fmt.Errorf("listen local egress front door: %w", err)
			return
		}
		g.ln = ln
		log.Printf("[egress] panel-local front door listening=%s advertise=%s network=%s",
			ln.Addr(), g.cfg.Advertise, g.cfg.DockerNet)
		go g.serve(ln)
		go func() {
			<-g.s.ctx.Done()
			_ = ln.Close()
		}()
	})
}

func (g *localEgressGateway) ready() error {
	if g == nil {
		return errors.New("panel-local egress front door is disabled")
	}
	g.start()
	if g.startErr != nil {
		return g.startErr
	}
	if g.ln == nil {
		return errors.New("panel-local egress front door is not listening")
	}
	return nil
}

func (g *localEgressGateway) register(taskID int64, reservationID, token string, expiresAt time.Time) error {
	if taskID <= 0 || strings.TrimSpace(reservationID) == "" || strings.TrimSpace(token) == "" {
		return db.ErrEgressReservation
	}
	if err := g.ready(); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneLocked(time.Now())
	g.tasks[taskID] = localEgressEntry{
		reservationID: reservationID, token: token, expiresAt: expiresAt,
	}
	return nil
}

func (g *localEgressGateway) unregister(taskID int64, reservationID string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.tasks[taskID]
	if ok && (reservationID == "" || entry.reservationID == reservationID) {
		delete(g.tasks, taskID)
	}
}

func (g *localEgressGateway) URLs(taskID int64) (proxyURL, socks5URL, dockerNet string, err error) {
	if g == nil {
		return "", "", "", errors.New("panel-local egress front door is disabled")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneLocked(time.Now())
	entry, ok := g.tasks[taskID]
	if !ok || time.Now().After(entry.expiresAt) {
		return "", "", "", db.ErrEgressReservation
	}
	user := (&urlUser{name: entry.token}).String()
	return "http://" + user + "@" + g.cfg.Advertise,
		"socks5://" + user + "@" + g.cfg.Advertise,
		strings.TrimSpace(g.cfg.DockerNet), nil
}

// urlUser keeps the token opaque in a proxy URL without relying on string
// concatenation rules for userinfo. The token alphabet is base64url, so it
// needs no escaping, but this keeps that fact in one place.
type urlUser struct{ name string }

func (u *urlUser) String() string {
	if u == nil || u.name == "" {
		return ""
	}
	return u.name
}

func (g *localEgressGateway) pruneLocked(now time.Time) {
	for taskID, entry := range g.tasks {
		if !now.Before(entry.expiresAt) {
			delete(g.tasks, taskID)
		}
	}
}

func (g *localEgressGateway) serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || g.s.ctx.Err() != nil {
				return
			}
			log.Printf("[egress] local front door accept: %v", err)
			continue
		}
		select {
		case g.slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		go func(conn net.Conn) {
			defer func() {
				<-g.slots
				_ = conn.Close()
			}()
			g.serveConn(conn)
		}(conn)
	}
}

func (g *localEgressGateway) serveConn(conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	br := bufio.NewReader(conn)
	first, err := br.Peek(1)
	if err != nil {
		return
	}
	if first[0] == 0x05 {
		g.serveSOCKS5(conn, br)
		return
	}
	g.serveHTTP(conn, br)
}

func (g *localEgressGateway) serveHTTP(conn net.Conn, br *bufio.Reader) {
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	token := proxyAuthorizationToken(req.Header.Get("Proxy-Authorization"))
	res, err := g.validate(token)
	if err != nil {
		writeLocalProxyAuthRequired(conn)
		return
	}
	if err := g.acquireAndServe(res, token, conn, func() error {
		if req.Method == http.MethodConnect {
			return g.s.handlePanelConnect(context.Background(), conn, br, req, res, token, "panel-local")
		}
		return g.s.handlePanelPlainHTTP(context.Background(), conn, br, req, res, token, "panel-local")
	}); err != nil {
		log.Printf("[egress] local task=%d proxy closed: %v", res.TaskID, err)
	}
}

func (g *localEgressGateway) serveSOCKS5(conn net.Conn, br *bufio.Reader) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(br, head); err != nil || head[0] != 0x05 {
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(br, methods); err != nil {
		return
	}
	auth := false
	for _, method := range methods {
		if method == 0x02 {
			auth = true
			break
		}
	}
	if !auth {
		_, _ = conn.Write([]byte{0x05, 0xff})
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x02}); err != nil {
		return
	}
	version := make([]byte, 1)
	if _, err := io.ReadFull(br, version); err != nil || version[0] != 0x01 {
		return
	}
	ulen, err := br.ReadByte()
	if err != nil {
		return
	}
	username := make([]byte, int(ulen))
	if _, err := io.ReadFull(br, username); err != nil {
		return
	}
	plen, err := br.ReadByte()
	if err != nil {
		return
	}
	password := make([]byte, int(plen))
	if _, err := io.ReadFull(br, password); err != nil {
		return
	}
	_ = password
	token := string(username)
	res, err := g.validate(token)
	if err != nil {
		_, _ = conn.Write([]byte{0x01, 0x01})
		return
	}
	if _, err := conn.Write([]byte{0x01, 0x00}); err != nil {
		return
	}
	host, port, requestRaw, err := readSOCKS5Request(br)
	if err != nil {
		return
	}
	requestID := uuid.NewString()
	target := net.JoinHostPort(host, strconv.Itoa(port))
	if !db.ProxyScopeAllowsTarget(authorizationScopeEntries(res.Scope), host) {
		g.s.recordEgressAccess(res, "panel-local", "proxy.deny", target,
			"target is outside the frozen scope", "socks5", requestID, "")
		_, _ = conn.Write(socks5FailureReply(0x02))
		return
	}
	if err := g.acquireAndServe(res, token, conn, func() error {
		tunnel, err := g.s.openTaskTunnel(res, token, "socks5", host, port, requestID)
		if err != nil {
			g.s.recordEgressAccess(res, "panel-local", "proxy.deny", target,
				truncateProbeReason(err.Error()), "socks5", requestID, "")
			_, _ = conn.Write(socks5FailureReply(0x01))
			return err
		}
		defer tunnel.Close()
		raw := append([]byte{0x05, 0x01, 0x00}, requestRaw...)
		if _, err := tunnel.Write(raw); err != nil {
			return err
		}
		tbr := bufio.NewReader(tunnel)
		resolvedIP, _, err := relaySOCKS5HandshakeMode(tunnel, tbr, conn, false)
		if err != nil {
			g.s.recordEgressAccess(res, "panel-local", "proxy.deny", target,
				truncateProbeReason(err.Error()), "socks5", requestID, "")
			return err
		}
		g.s.recordEgressAccess(res, "panel-local", "proxy.connect", target,
			"", "socks5", requestID, resolvedIP)
		relayBuffered(conn, br, tunnel, tbr)
		return nil
	}); err != nil {
		log.Printf("[egress] local task=%d socks closed: %v", res.TaskID, err)
	}
}

func (g *localEgressGateway) validate(token string) (*db.EgressReservation, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, db.ErrEgressReservation
	}
	store := g.s.taskExecutionStore()
	if store == nil {
		return nil, db.ErrEgressReservation
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return store.ValidateLocalEgressToken(ctx, token)
}

func (g *localEgressGateway) acquireAndServe(
	res *db.EgressReservation, token string, conn net.Conn, serve func() error,
) error {
	store := g.s.taskExecutionStore()
	if store == nil {
		return db.ErrEgressReservation
	}
	acqCtx, acqCancel := context.WithTimeout(context.Background(), 5*time.Second)
	err := store.AcquireEgressStream(acqCtx, res.ReservationID)
	acqCancel()
	if err != nil {
		return err
	}
	defer func() {
		relCtx, relCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = store.ReleaseEgressStream(relCtx, res.ReservationID)
		relCancel()
	}()
	deadline := minTime(res.ExpiresAt, time.Now().Add(5*time.Minute))
	_ = conn.SetDeadline(deadline)
	defer conn.SetDeadline(time.Time{})
	return serve()
}

func proxyAuthorizationToken(header string) string {
	header = strings.TrimSpace(header)
	if len(header) < 6 || !strings.EqualFold(header[:6], "Basic ") {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(header[6:]))
	if err != nil {
		return ""
	}
	user, _, ok := strings.Cut(string(raw), ":")
	if !ok {
		return ""
	}
	return user
}

func writeLocalProxyAuthRequired(conn net.Conn) {
	_, _ = io.WriteString(conn,
		"HTTP/1.1 407 Proxy Authentication Required\r\n"+
			"Proxy-Authenticate: Basic realm=\"suncrow\"\r\n"+
			"Content-Length: 0\r\n"+
			"Connection: close\r\n\r\n")
}

// readSOCKS5Request reads VER/CMD/RSV/ATYP/DST/PORT after the front door has
// already authenticated the client. The returned bytes exclude the greeting
// because the tunnel expects the front door to supply its own no-auth greeting.
func readSOCKS5Request(br *bufio.Reader) (string, int, []byte, error) {
	var raw []byte
	header := make([]byte, 4)
	if _, err := io.ReadFull(br, header); err != nil {
		return "", 0, nil, err
	}
	raw = append(raw, header...)
	if header[0] != 0x05 || header[1] != 0x01 {
		return "", 0, nil, errors.New("only SOCKS5 CONNECT is supported")
	}
	var host string
	switch header[3] {
	case 0x01:
		addr := make([]byte, 4)
		if _, err := io.ReadFull(br, addr); err != nil {
			return "", 0, nil, err
		}
		raw = append(raw, addr...)
		ip, _ := netip.AddrFromSlice(addr)
		host = ip.String()
	case 0x03:
		length, err := br.ReadByte()
		if err != nil {
			return "", 0, nil, err
		}
		raw = append(raw, length)
		name := make([]byte, int(length))
		if _, err := io.ReadFull(br, name); err != nil {
			return "", 0, nil, err
		}
		raw = append(raw, name...)
		host = string(name)
	case 0x04:
		addr := make([]byte, 16)
		if _, err := io.ReadFull(br, addr); err != nil {
			return "", 0, nil, err
		}
		raw = append(raw, addr...)
		ip, _ := netip.AddrFromSlice(addr)
		host = ip.String()
	default:
		return "", 0, nil, errors.New("unsupported SOCKS5 address type")
	}
	portRaw := make([]byte, 2)
	if _, err := io.ReadFull(br, portRaw); err != nil {
		return "", 0, nil, err
	}
	raw = append(raw, portRaw...)
	port := int(binary.BigEndian.Uint16(portRaw))
	if port <= 0 {
		return "", 0, nil, errors.New("invalid SOCKS5 port")
	}
	return host, port, raw, nil
}
