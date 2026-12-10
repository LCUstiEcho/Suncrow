package linkclient

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/sandbox"
)

// PivotOptions configures one agent's pivot role. A downstream agent sets
// Listen so an upstream agent can reach it. An entry agent sets Next so its
// task egress is carried by the next hop instead of the local network.
type PivotOptions struct {
	Listen         string
	Token          []byte
	Domains        []string
	CIDRs          []string
	TTL            time.Duration
	MaxConns       int
	AllowedSources []string
	AllowPublic    bool
	Next           *PivotNext
	// ProbeViaChain makes reachability probes follow the same pivot route as
	// task egress. Without it a multi-hop entry agent can never produce the
	// evidence the panel requires before scheduling a task on it.
	ProbeViaChain bool
}

// PivotNext is the authenticated, pinned next hop in a pivot chain.
type PivotNext struct {
	Endpoint    string
	Token       []byte
	Fingerprint string
}

type pivotServer struct {
	nodeID         string
	companyID      int64
	token          []byte
	domains        []string
	cidrs          []string
	expiresAt      time.Time
	maxConns       int
	allowedSources []netip.Prefix
	next           *pivotClient
	fingerprint    string

	ctx    context.Context
	cancel context.CancelFunc
	ln     net.Listener
	sem    chan struct{}

	wg   sync.WaitGroup
	mu   sync.Mutex
	conn map[net.Conn]struct{}

	closeOnce sync.Once
}

type pivotClient struct {
	endpoint    string
	token       []byte
	companyID   int64
	fingerprint string
	tlsConfig   *tls.Config
	dialer      *net.Dialer
}

// startPivot validates the listener configuration, loads or creates its pinned
// TLS certificate, and starts accepting upstream agent connections.
func startPivot(
	ctx context.Context, opts PivotOptions, companyID int64, nodeID, dataDir string, next *pivotClient,
) (*pivotServer, error) {
	if companyID <= 0 {
		return nil, errors.New("pivot listener requires a company binding")
	}
	listen, listenIP, sources, expiresAt, maxConns, err := normalizePivotOptions(opts)
	if err != nil {
		return nil, err
	}
	cert, fingerprint, err := loadOrCreatePivotCertificate(dataDir, listenIP)
	if err != nil {
		return nil, err
	}
	tlsConfig := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	}
	ln, err := tls.Listen("tcp", listen, tlsConfig)
	if err != nil {
		return nil, fmt.Errorf("listen pivot %s: %w", listen, err)
	}
	pctx, cancel := context.WithCancel(ctx)
	srv := &pivotServer{
		nodeID:         nodeID,
		companyID:      companyID,
		token:          append([]byte(nil), opts.Token...),
		domains:        append([]string(nil), opts.Domains...),
		cidrs:          append([]string(nil), opts.CIDRs...),
		expiresAt:      expiresAt,
		maxConns:       maxConns,
		allowedSources: sources,
		next:           next,
		fingerprint:    fingerprint,
		ctx:            pctx,
		cancel:         cancel,
		ln:             ln,
		sem:            make(chan struct{}, maxConns),
		conn:           map[net.Conn]struct{}{},
	}
	log.Printf(
		"[pivot] listening=%s node=%s tls=%s ttl=%s max_conns=%d next=%t",
		ln.Addr(), nodeID, fingerprint, time.Until(expiresAt).Round(time.Second), maxConns, next != nil,
	)
	if len(sources) == 0 {
		if opts.AllowPublic {
			log.Printf("[pivot] WARNING: no source allowlist; any reachable host can attempt token authentication")
		} else {
			log.Printf("[pivot] no source allowlist; listener is loopback-only")
		}
	}
	go srv.serve()
	return srv, nil
}

func normalizePivotOptions(
	opts PivotOptions,
) (string, netip.Addr, []netip.Prefix, time.Time, int, error) {
	listen, listenIP, err := normalizePivotListen(opts.Listen, opts.AllowPublic)
	if err != nil {
		return "", netip.Addr{}, nil, time.Time{}, 0, err
	}
	if err := validatePivotToken(opts.Token); err != nil {
		return "", netip.Addr{}, nil, time.Time{}, 0, fmt.Errorf("pivot token: %w", err)
	}
	if len(opts.Domains) == 0 && len(opts.CIDRs) == 0 {
		return "", netip.Addr{}, nil, time.Time{}, 0, errors.New("pivot scope is empty")
	}
	if _, err := sandbox.NewEgressPolicy("pivot-validate", opts.Domains, opts.CIDRs, nil); err != nil {
		return "", netip.Addr{}, nil, time.Time{}, 0, err
	}
	ttl := opts.TTL
	if ttl == 0 {
		ttl = time.Hour
	}
	if ttl < 0 || ttl > 7*24*time.Hour {
		return "", netip.Addr{}, nil, time.Time{}, 0, errors.New("pivot TTL must be between 0 and 168h")
	}
	maxConns := opts.MaxConns
	if maxConns == 0 {
		maxConns = 32
	}
	if maxConns < 0 || maxConns > 1024 {
		return "", netip.Addr{}, nil, time.Time{}, 0, errors.New("pivot max connections must be between 1 and 1024")
	}
	sources, err := parsePivotSources(opts.AllowedSources, opts.AllowPublic)
	if err != nil {
		return "", netip.Addr{}, nil, time.Time{}, 0, err
	}
	if !opts.AllowPublic && !listenIP.IsLoopback() && len(sources) == 0 {
		return "", netip.Addr{}, nil, time.Time{}, 0, errors.New(
			"pivot listener on a non-loopback address requires --pivot-allowed-sources",
		)
	}
	return listen, listenIP, sources, time.Now().Add(ttl), maxConns, nil
}

func normalizePivotListen(raw string, allowPublic bool) (string, netip.Addr, error) {
	raw = strings.TrimSpace(raw)
	host, portRaw, err := net.SplitHostPort(raw)
	if err != nil {
		return "", netip.Addr{}, fmt.Errorf("pivot listen must be host:port: %w", err)
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil || port < 0 || port > 65535 {
		return "", netip.Addr{}, fmt.Errorf("invalid pivot listen port %q", portRaw)
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		host = "0.0.0.0"
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return "", netip.Addr{}, errors.New("pivot listen host must be an IP literal")
	}
	addr = addr.Unmap()
	if addr.IsUnspecified() && !allowPublic {
		return "", netip.Addr{}, errors.New(
			"refusing to bind pivot to all interfaces without --pivot-allow-public",
		)
	}
	if !allowPublic && !isPivotPrivateAddr(addr) {
		return "", netip.Addr{}, fmt.Errorf(
			"refusing to bind pivot to public address %s without --pivot-allow-public", addr,
		)
	}
	return net.JoinHostPort(addr.String(), strconv.Itoa(port)), addr, nil
}

func parsePivotSources(raw []string, allowPublic bool) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		var pfx netip.Prefix
		if strings.Contains(item, "/") {
			parsed, err := netip.ParsePrefix(item)
			if err != nil {
				return nil, fmt.Errorf("invalid pivot allowed source %q: %w", item, err)
			}
			pfx = parsed.Masked()
		} else {
			addr, err := netip.ParseAddr(item)
			if err != nil {
				return nil, fmt.Errorf("invalid pivot allowed source %q: %w", item, err)
			}
			addr = addr.Unmap()
			pfx = netip.PrefixFrom(addr, addr.BitLen())
		}
		if !allowPublic {
			if pfx.Bits() == 0 {
				return nil, fmt.Errorf("pivot allowed source %q is a default route", item)
			}
			if !isPivotPrivateAddr(pfx.Addr()) {
				return nil, fmt.Errorf("pivot allowed source %q is not a private network", item)
			}
		}
		out = append(out, pfx)
	}
	return out, nil
}

func isPivotPrivateAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() {
		return true
	}
	return netip.MustParsePrefix("100.64.0.0/10").Contains(addr)
}

func validatePivotToken(token []byte) error {
	if len(token) < pivotMinTokenBytes {
		return fmt.Errorf("must be at least %d bytes", pivotMinTokenBytes)
	}
	if strings.TrimSpace(string(token)) != string(token) {
		return errors.New("must not have leading or trailing whitespace")
	}
	return nil
}

func newPivotClient(next *PivotNext, companyID int64) (*pivotClient, error) {
	if next == nil {
		return nil, nil
	}
	endpoint := strings.TrimSpace(next.Endpoint)
	host, portRaw, err := net.SplitHostPort(endpoint)
	if err != nil {
		return nil, fmt.Errorf("pivot next must be host:port: %w", err)
	}
	if strings.TrimSpace(host) == "" {
		return nil, errors.New("pivot next host is empty")
	}
	if !validPivotHost(host) {
		return nil, errors.New("pivot next host contains invalid characters")
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("invalid pivot next port %q", portRaw)
	}
	if err := validatePivotToken(next.Token); err != nil {
		return nil, fmt.Errorf("pivot next token: %w", err)
	}
	fingerprint, err := normalizePivotFingerprint(next.Fingerprint)
	if err != nil {
		return nil, err
	}
	tlsConfig, err := pivotTLSClientConfig(fingerprint)
	if err != nil {
		return nil, err
	}
	return &pivotClient{
		endpoint:    net.JoinHostPort(host, strconv.Itoa(port)),
		token:       append([]byte(nil), next.Token...),
		companyID:   companyID,
		fingerprint: fingerprint,
		tlsConfig:   tlsConfig,
		dialer:      &net.Dialer{Timeout: pivotDialTimeout, KeepAlive: 30 * time.Second},
	}, nil
}

func (c *pivotClient) Dial(
	ctx context.Context,
	chain []string,
	taskID, requestID, host string,
	port int,
	protocol string,
) (net.Conn, netip.Addr, error) {
	if c == nil {
		return nil, netip.Addr{}, errors.New("pivot next hop is not configured")
	}
	if c.companyID <= 0 {
		return nil, netip.Addr{}, errors.New("pivot next hop requires a company binding")
	}
	now := time.Now()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = now.Add(5 * time.Minute)
	}
	if strings.TrimSpace(requestID) == "" {
		requestID, _ = newPivotNonce()
	}
	req := pivotRequest{
		V: 1, RequestID: requestID, TaskID: taskID, CompanyID: c.companyID,
		Host: host, Port: port, Protocol: protocol, Deadline: deadline,
		Chain: append([]string(nil), chain...),
	}
	if err := req.validate(now); err != nil {
		return nil, netip.Addr{}, fmt.Errorf("pivot request: %w", err)
	}
	requestJSON, err := marshalPivotJSON(req)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	clientNonce, err := newPivotNonce()
	if err != nil {
		return nil, netip.Addr{}, err
	}

	dialCtx := ctx
	var cancel context.CancelFunc
	if handshakeDeadline := minTime(deadline, now.Add(pivotHandshakeTimeout)); handshakeDeadline.Before(deadline) {
		dialCtx, cancel = context.WithDeadline(ctx, handshakeDeadline)
		defer cancel()
	}
	td := &tls.Dialer{NetDialer: c.dialer, Config: c.tlsConfig}
	conn, err := td.DialContext(dialCtx, "tcp", c.endpoint)
	if err != nil {
		return nil, netip.Addr{}, fmt.Errorf("dial pivot %s: %w", c.endpoint, err)
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = conn.Close()
		}
	}()
	handshakeDeadline := time.Now().Add(pivotHandshakeTimeout)
	if deadline.Before(handshakeDeadline) {
		handshakeDeadline = deadline
	}
	if err := conn.SetDeadline(handshakeDeadline); err != nil {
		return nil, netip.Addr{}, err
	}
	br := bufio.NewReader(conn)
	if _, err := fmt.Fprintf(conn, "%s %s\n", pivotProtocolMagic, clientNonce); err != nil {
		return nil, netip.Addr{}, fmt.Errorf("write pivot hello: %w", err)
	}
	serverLine, err := readPivotLine(br, 256)
	if err != nil {
		return nil, netip.Addr{}, fmt.Errorf("read pivot challenge: %w", err)
	}
	serverNonce, serverProofRaw, ok := strings.Cut(serverLine, " ")
	if !ok {
		return nil, netip.Addr{}, errors.New("invalid pivot challenge")
	}
	if err := parsePivotNonce(serverNonce); err != nil {
		return nil, netip.Addr{}, errors.New("invalid pivot challenge nonce")
	}
	serverProof, err := parsePivotProof(serverProofRaw)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	expectedServer := pivotServerProof(c.token, clientNonce, serverNonce)
	if !hmac.Equal(serverProof, expectedServer) {
		return nil, netip.Addr{}, errors.New("pivot server authentication failed")
	}
	if _, err := conn.Write(append(requestJSON, '\n')); err != nil {
		return nil, netip.Addr{}, fmt.Errorf("write pivot request: %w", err)
	}
	clientProof := hex.EncodeToString(pivotClientProof(c.token, clientNonce, serverNonce, requestJSON))
	if _, err := io.WriteString(conn, clientProof+"\n"); err != nil {
		return nil, netip.Addr{}, fmt.Errorf("write pivot proof: %w", err)
	}
	responseLine, err := readPivotLine(br, pivotMaxJSONBytes)
	if err != nil {
		return nil, netip.Addr{}, fmt.Errorf("read pivot response: %w", err)
	}
	var resp pivotResponse
	if err := json.Unmarshal([]byte(responseLine), &resp); err != nil {
		return nil, netip.Addr{}, fmt.Errorf("parse pivot response: %w", err)
	}
	if !resp.OK {
		code := strings.TrimSpace(resp.Error)
		if code == "" {
			code = "rejected"
		}
		return nil, netip.Addr{}, fmt.Errorf("pivot rejected request: %s", code)
	}
	resolved, err := parsePivotResolved(resp.ResolvedIP)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	effective := resp.ExpiresAt
	if effective.IsZero() {
		effective = deadline
	}
	if !effective.After(time.Now()) {
		return nil, resolved, errors.New("pivot response deadline has expired")
	}
	if err := conn.SetDeadline(effective); err != nil {
		return nil, resolved, err
	}
	closeOnError = false
	return conn, resolved, nil
}

func (s *pivotServer) serve() {
	for {
		raw, err := s.ln.Accept()
		if err != nil {
			if s.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("[pivot] accept: %v", err)
			continue
		}
		if !s.sourceAllowed(raw.RemoteAddr()) {
			log.Printf("[pivot] rejected source %s", raw.RemoteAddr())
			_ = raw.Close()
			continue
		}
		select {
		case s.sem <- struct{}{}:
		default:
			_ = raw.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer func() {
				<-s.sem
				s.wg.Done()
			}()
			s.serveConn(raw)
		}()
	}
}

func (s *pivotServer) sourceAllowed(remote net.Addr) bool {
	if len(s.allowedSources) == 0 {
		return true
	}
	tcp, ok := remote.(*net.TCPAddr)
	if !ok || tcp.IP == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(tcp.IP)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	for _, pfx := range s.allowedSources {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

func (s *pivotServer) serveConn(conn net.Conn) {
	defer conn.Close()
	s.track(conn)
	defer s.untrack(conn)
	_ = conn.SetDeadline(time.Now().Add(pivotHandshakeTimeout))
	br := bufio.NewReader(conn)
	hello, err := readPivotLine(br, 256)
	if err != nil {
		return
	}
	magic, clientNonce, ok := strings.Cut(hello, " ")
	if !ok || magic != pivotProtocolMagic || parsePivotNonce(clientNonce) != nil {
		return
	}
	serverNonce, err := newPivotNonce()
	if err != nil {
		return
	}
	serverProof := hex.EncodeToString(pivotServerProof(s.token, clientNonce, serverNonce))
	if _, err := fmt.Fprintf(conn, "%s %s\n", serverNonce, serverProof); err != nil {
		return
	}
	requestLine, err := readPivotLine(br, pivotMaxJSONBytes)
	if err != nil {
		return
	}
	var req pivotRequest
	if err := json.Unmarshal([]byte(requestLine), &req); err != nil {
		s.writeResponse(conn, pivotResponse{Error: pivotErrInvalidRequest})
		return
	}
	if err := req.validate(time.Now()); err != nil {
		s.writeResponse(conn, pivotResponse{Error: pivotErrInvalidRequest})
		log.Printf("[pivot] invalid request: %v", err)
		return
	}
	proofLine, err := readPivotLine(br, 128)
	if err != nil {
		return
	}
	clientProof, err := parsePivotProof(proofLine)
	expected := pivotClientProof(s.token, clientNonce, serverNonce, []byte(requestLine))
	if err != nil || !hmac.Equal(clientProof, expected) {
		s.writeResponse(conn, pivotResponse{Error: pivotErrAuth})
		log.Printf("[pivot] authentication failed from %s", conn.RemoteAddr())
		return
	}
	if containsPivotNode(req.Chain, s.nodeID) {
		s.writeResponse(conn, pivotResponse{Error: pivotErrChainLoop})
		return
	}
	if len(req.Chain) >= pivotMaxHops {
		s.writeResponse(conn, pivotResponse{Error: pivotErrHopLimit})
		return
	}
	if req.CompanyID != s.companyID {
		s.writeResponse(conn, pivotResponse{Error: pivotErrCompany})
		return
	}
	now := time.Now()
	if !s.expiresAt.After(now) {
		s.writeResponse(conn, pivotResponse{Error: pivotErrExpired})
		return
	}
	effective, err := pivotEffectiveDeadline(now, req.Deadline, s.expiresAt)
	if err != nil {
		s.writeResponse(conn, pivotResponse{Error: pivotErrDeadline})
		return
	}
	scopeID := strings.TrimSpace(req.TaskID)
	if scopeID == "" {
		scopeID = "pivot-" + req.RequestID
	}
	logger := sandbox.NewEgressLogger(scopeID, "", log.Writer())
	defer logger.Close()
	policy, err := sandbox.NewEgressPolicy(scopeID, s.domains, s.cidrs, logger)
	if err != nil {
		s.writeResponse(conn, pivotResponse{Error: pivotErrInvalidRequest})
		log.Printf("[pivot] build policy: %v", err)
		return
	}
	if s.next != nil {
		chain := appendPivotNode(req.Chain, s.nodeID)
		policy.DialVia = func(ctx context.Context, host string, port int, protocol string) (net.Conn, netip.Addr, error) {
			return s.next.Dial(ctx, chain, req.TaskID, req.RequestID, host, port, protocol)
		}
	}
	runCtx, cancel := context.WithDeadline(s.ctx, effective)
	defer cancel()
	target, resolved, err := policy.DialPinned(runCtx, req.Host, req.Port, req.Protocol)
	if err != nil {
		code := pivotErrorCode(err, s.next != nil)
		s.writeResponse(conn, pivotResponse{Error: code})
		log.Printf(
			"[pivot] deny task=%s request=%s target=%s:%d code=%s err=%v",
			req.TaskID, req.RequestID, req.Host, req.Port, code, err,
		)
		return
	}
	defer target.Close()
	s.track(target)
	defer s.untrack(target)
	if err := s.writeResponse(conn, pivotResponse{
		OK: true, ResolvedIP: resolved.String(), ExpiresAt: effective,
	}); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	_ = target.SetDeadline(effective)
	log.Printf(
		"[pivot] relay task=%s request=%s target=%s:%d resolved=%s chain=%v",
		req.TaskID, req.RequestID, req.Host, req.Port, resolved, appendPivotNode(req.Chain, s.nodeID),
	)
	bytes := relayPivot(conn, br, target)
	logger.Log(sandbox.EgressLogEntry{
		TaskID:     req.TaskID,
		Host:       req.Host,
		Port:       req.Port,
		ResolvedIP: resolved.String(),
		Protocol:   req.Protocol,
		Decision:   "allow",
		Bytes:      bytes,
	})
}

func (s *pivotServer) writeResponse(conn net.Conn, resp pivotResponse) error {
	raw, err := marshalPivotJSON(resp)
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(pivotHandshakeTimeout))
	_, err = conn.Write(append(raw, '\n'))
	return err
}

func (s *pivotServer) track(conn net.Conn) {
	s.mu.Lock()
	s.conn[conn] = struct{}{}
	s.mu.Unlock()
}

func (s *pivotServer) untrack(conn net.Conn) {
	s.mu.Lock()
	delete(s.conn, conn)
	s.mu.Unlock()
}

func (s *pivotServer) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.cancel()
		if s.ln != nil {
			_ = s.ln.Close()
		}
		s.mu.Lock()
		for conn := range s.conn {
			_ = conn.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
	})
}

func containsPivotNode(chain []string, node string) bool {
	for _, hop := range chain {
		if hop == node {
			return true
		}
	}
	return false
}

func appendPivotNode(chain []string, node string) []string {
	out := make([]string, 0, len(chain)+1)
	out = append(out, chain...)
	out = append(out, node)
	return out
}

func pivotErrorCode(err error, hasNext bool) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return pivotErrDeadline
	}
	text := err.Error()
	if strings.Contains(text, "egress denied") {
		return pivotErrScope
	}
	for _, code := range []string{
		pivotErrScope, pivotErrCompany, pivotErrChainLoop, pivotErrHopLimit,
		pivotErrExpired, pivotErrDeadline, pivotErrAuth,
	} {
		if strings.Contains(text, code) {
			return code
		}
	}
	if hasNext {
		return pivotErrNextHop
	}
	return pivotErrDial
}

func relayPivot(client net.Conn, clientBuf io.Reader, target net.Conn) int64 {
	var wg sync.WaitGroup
	var c2t, t2c int64
	wg.Add(2)
	go func() {
		defer wg.Done()
		c2t, _ = io.Copy(target, clientBuf)
		closePivotWrite(target)
	}()
	go func() {
		defer wg.Done()
		t2c, _ = io.Copy(client, target)
		closePivotWrite(client)
	}()
	wg.Wait()
	return c2t + t2c
}

func closePivotWrite(conn net.Conn) {
	if cw, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}
