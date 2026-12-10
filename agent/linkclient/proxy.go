package linkclient

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/LCUstiEcho/suncrow/link"
	"github.com/LCUstiEcho/suncrow/sandbox"
)

type proxyRuntime struct {
	active   atomic.Int64
	rejected atomic.Int64
}

func serveProxyStreams(
	ctx context.Context, session *yamux.Session, identity *Identity,
	stats *proxyRuntime, registry *reservationRegistry, tracker *activeProxyRegistry,
	pivotNext *pivotClient, probeViaChain bool,
) {
	if identity.ExecutionMode != "tunnel" {
		return
	}
	limit := identity.Capacity
	if limit <= 0 {
		limit = 1
	}
	slots := make(chan struct{}, limit)
	for {
		stream, err := session.AcceptStream()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			stats.rejected.Add(1)
			_ = stream.Close()
			continue
		}
		stats.active.Add(1)
		go func() {
			defer func() {
				stats.active.Add(-1)
				<-slots
			}()
			if err := serveProxyStream(
				ctx, stream, identity, registry, tracker, pivotNext, probeViaChain,
			); err != nil {
				stats.rejected.Add(1)
				log.Printf("[agent] proxy stream rejected: %v", err)
			}
		}()
	}
}

func serveProxyStream(
	ctx context.Context, stream net.Conn, identity *Identity,
	registry *reservationRegistry, tracker *activeProxyRegistry,
	pivotNext *pivotClient, probeViaChain bool,
) error {
	defer stream.Close()
	_ = stream.SetReadDeadline(time.Now().Add(link.DefaultHandshakeTimeout))
	header, err := link.ReadStreamHeader(stream)
	if err != nil {
		return fmt.Errorf("read stream header: %w", err)
	}
	now := time.Now()
	req, err := link.DecodeAnyProxyRequest(header, now)
	if err != nil {
		return err
	}
	if req.CompanyID <= 0 {
		return fmt.Errorf("proxy request has no company")
	}
	if identity.CompanyID <= 0 {
		return errors.New("agent has no company binding; re-enroll this agent")
	}
	if req.CompanyID != identity.CompanyID {
		return fmt.Errorf("proxy request company %d does not match agent company %d", req.CompanyID, identity.CompanyID)
	}

	_ = stream.SetDeadline(req.Deadline)
	defer stream.SetDeadline(time.Time{})
	var reservation *tunnelReservation
	if req.Purpose == link.ProxyPurposeTaskEgress {
		reservation, err = registry.acquire(req, now)
		if err != nil {
			return err
		}
		defer registry.releaseStream(reservation)
	}
	logger := sandbox.NewEgressLogger("", "", io.Discard)
	defer logger.Close()
	taskScopeID := "probe-" + req.RequestID
	domains, cidrs := req.ScopeDomains, req.ScopeCIDRs
	if reservation != nil {
		taskScopeID = req.TaskID
		domains, cidrs = reservation.Domains, reservation.CIDRs
	}
	policy, err := sandbox.NewEgressPolicy(
		taskScopeID,
		domains,
		cidrs,
		logger,
	)
	if err != nil {
		return fmt.Errorf("build probe policy: %w", err)
	}
	usePivot := pivotNext != nil && (reservation != nil || probeViaChain)
	var active *activeProxyTarget
	if reservation != nil {
		defer func() {
			if active == nil {
				return
			}
			if tracker != nil {
				tracker.remove(req.TaskID, active)
			}
			_ = active.conn.Close()
		}()
	}
	if usePivot {
		chain := make([]string, 0, 1)
		if identity.RunnerID != "" {
			chain = append(chain, identity.RunnerID)
		}
		policy.DialVia = func(ctx context.Context, host string, port int, _ string) (net.Conn, netip.Addr, error) {
			conn, resolved, err := pivotNext.Dial(
				ctx, chain, req.TaskID, req.RequestID, host, port, "tcp",
			)
			if err != nil {
				return nil, resolved, err
			}
			target := &activeProxyTarget{host: host, port: port, resolved: resolved, conn: conn}
			if tracker != nil && req.TaskID != "" {
				tracker.add(req.TaskID, target)
			}
			active = target
			return conn, resolved, nil
		}
	} else if reservation != nil && tracker != nil {
		dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
		policy.Dialer = func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			target := &activeProxyTarget{host: req.Host, port: req.Port, conn: conn}
			if host, _, err := net.SplitHostPort(address); err == nil {
				target.resolved, _ = netip.ParseAddr(host)
			}
			tracker.add(req.TaskID, target)
			active = target
			return conn, nil
		}
	}

	runCtx, cancel := context.WithDeadline(ctx, req.Deadline)
	defer cancel()
	br := bufio.NewReader(stream)
	switch req.Scheme {
	case "http-connect":
		if reservation != nil {
			_, err = sandbox.ServeHTTPConnectStream(
				runCtx, stream, br, policy, "task-http-connect", req.Host, req.Port,
			)
		} else {
			_, err = sandbox.ProbeHTTPConnectStream(
				runCtx, stream, br, policy, "reachability-http-connect", req.Host, req.Port,
			)
		}
	case "socks5":
		if reservation != nil {
			_, err = sandbox.ServeSOCKS5Stream(
				runCtx, stream, br, policy, "task-socks5", req.Host, req.Port,
			)
		} else {
			_, err = sandbox.ProbeSOCKS5Stream(
				runCtx, stream, br, policy, "reachability-socks5", req.Host, req.Port,
			)
		}
	default:
		err = fmt.Errorf("unsupported proxy scheme %q", req.Scheme)
	}
	if err != nil {
		return err
	}
	if reservation != nil {
		route := "direct"
		if usePivot {
			route = "pivot"
		}
		log.Printf(
			"[agent] task egress ok task=%s request=%s target=%s:%d route=%s",
			req.TaskID, req.RequestID, req.Host, req.Port, route,
		)
	} else {
		log.Printf("[agent] proxy probe ok request=%s target=%s:%d", req.RequestID, req.Host, req.Port)
	}
	return nil
}
