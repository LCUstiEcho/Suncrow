//go:build linux

package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/bishopfox/sliver/protobuf/clientpb"
	"github.com/bishopfox/sliver/protobuf/commonpb"
	"github.com/bishopfox/sliver/protobuf/rpcpb"
	"github.com/bishopfox/sliver/protobuf/sliverpb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"
)

const maxGRPCMessage = 256 << 20

type credentialBundle struct {
	Cert  string `json:"cert"`
	Key   string `json:"key"`
	CA    string `json:"ca"`
	Token string `json:"token"`
}

type tokenAuth struct {
	token string
}

func (t tokenAuth) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"Authorization": "Bearer " + t.token}, nil
}

func (tokenAuth) RequireTransportSecurity() bool {
	return true
}

func dialSliver(ctx context.Context, target targetConfig) (rpcpb.SliverRPCClient, *grpc.ClientConn, error) {
	u, err := url.Parse(strings.TrimSpace(target.Endpoint))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid endpoint: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "grpc+tls" && u.Scheme != "unix" {
		return nil, nil, fmt.Errorf("unsupported endpoint scheme %q", u.Scheme)
	}
	var creds credentials.TransportCredentials
	network := "tcp"
	address := u.Host
	var callCreds grpc.DialOption
	if u.Scheme == "unix" {
		network = "unix"
		address = u.Path
		creds = insecure.NewCredentials()
	} else {
		var bundle credentialBundle
		if len(target.Credential) == 0 {
			return nil, nil, errors.New("credential is required")
		}
		if err := json.Unmarshal(target.Credential, &bundle); err != nil {
			return nil, nil, fmt.Errorf("credential JSON: %w", err)
		}
		bundle.Token = strings.TrimSpace(bundle.Token)
		if bundle.Token == "" {
			return nil, nil, errors.New("credential requires operator token")
		}
		tlsCfg, err := buildTLSConfig(u.Hostname(), bundle, target.TLSMode, target.TLSFingerprint)
		if err != nil {
			return nil, nil, err
		}
		creds = credentials.NewTLS(tlsCfg)
		callCreds = grpc.WithPerRPCCredentials(tokenAuth{token: bundle.Token})
	}
	dialer := func(ctx context.Context, _ string) (net.Conn, error) {
		// A nil Proxy is deliberate: HTTP_PROXY/HTTPS_PROXY/ALL_PROXY must not
		// change the provider trust boundary.
		d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		return d.DialContext(ctx, network, address)
	}
	options := []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithContextDialer(dialer),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxGRPCMessage)),
	}
	if callCreds != nil {
		options = append(options, callCreds)
	}
	conn, err := grpc.NewClient("passthrough:///"+address, options...)
	if err != nil {
		return nil, nil, err
	}
	conn.Connect()
	waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		state := conn.GetState()
		if state == connectivity.Ready {
			break
		}
		if !conn.WaitForStateChange(waitCtx, state) {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("grpc connection: %w", waitCtx.Err())
		}
	}
	return rpcpb.NewSliverRPCClient(conn), conn, nil
}

func buildTLSConfig(serverName string, bundle credentialBundle, mode, fingerprint string) (*tls.Config, error) {
	if strings.TrimSpace(bundle.Cert) == "" || strings.TrimSpace(bundle.Key) == "" || strings.TrimSpace(bundle.CA) == "" {
		return nil, errors.New("credential requires cert, key and ca")
	}
	cert, err := tls.X509KeyPair([]byte(bundle.Cert), []byte(bundle.Key))
	if err != nil {
		return nil, fmt.Errorf("client certificate: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(bundle.CA)) {
		return nil, errors.New("ca certificate is not valid PEM")
	}
	pinned := strings.EqualFold(strings.TrimSpace(mode), "pinned")
	wantFingerprint := ""
	if pinned {
		wantFingerprint = normalizeFingerprint(fingerprint)
		if wantFingerprint == "" {
			return nil, errors.New("pinned TLS requires a fingerprint")
		}
	}
	cfg := &tls.Config{
		ServerName:   serverName,
		RootCAs:      roots,
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		// Sliver's server certificate is issued by the operator bundle CA with
		// SAN DNS:multiplayer, not the deployment hostname. The official
		// Sliver client therefore verifies the chain against the bundle CA
		// without hostname matching. Keep that trust anchor, optionally pin
		// the leaf fingerprint, and never offer insecure mode.
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("server presented no certificate")
			}
			leaf, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return err
			}
			intermediates := x509.NewCertPool()
			for _, raw := range rawCerts[1:] {
				c, err := x509.ParseCertificate(raw)
				if err == nil {
					intermediates.AddCert(c)
				}
			}
			opts := x509.VerifyOptions{Roots: roots, Intermediates: intermediates}
			if _, err := leaf.Verify(opts); err != nil {
				return err
			}
			if pinned {
				sum := sha256.Sum256(rawCerts[0])
				if got := hex.EncodeToString(sum[:]); got != wantFingerprint {
					return fmt.Errorf("server certificate fingerprint mismatch: got %s", got)
				}
			}
			return nil
		},
	}
	return cfg, nil
}

func normalizeFingerprint(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	raw = strings.ReplaceAll(raw, ":", "")
	raw = strings.ReplaceAll(raw, " ", "")
	return raw
}

func testProvider(ctx context.Context, target targetConfig) (string, time.Duration, error) {
	started := time.Now()
	rpc, conn, err := dialSliver(ctx, target)
	if err != nil {
		return "", 0, err
	}
	defer conn.Close()
	v, err := rpc.GetVersion(ctx, &commonpb.Empty{})
	if err != nil {
		return "", 0, err
	}
	version := fmt.Sprintf("%d.%d.%d", v.GetMajor(), v.GetMinor(), v.GetPatch())
	if v.GetCommit() != "" {
		version += "+" + v.GetCommit()
	}
	return version, time.Since(started), nil
}

func syncSessions(ctx context.Context, rpc rpcpb.SliverRPCClient) ([]sessionSnapshot, error) {
	out := []sessionSnapshot{}
	sessions, err := rpc.GetSessions(ctx, &commonpb.Empty{})
	if err != nil {
		return nil, err
	}
	for _, s := range sessions.GetSessions() {
		out = append(out, sessionSnapshot{
			ExternalID:    s.GetID(),
			SessionKind:   "interactive",
			SliverName:    s.GetName(),
			Hostname:      s.GetHostname(),
			Username:      s.GetUsername(),
			OS:            s.GetOS(),
			Arch:          s.GetArch(),
			PID:           int(s.GetPID()),
			ProcessName:   s.GetFilename(),
			Transport:     s.GetTransport(),
			RemoteAddress: s.GetRemoteAddress(),
			ActiveC2:      s.GetActiveC2(),
			ProxyURL:      s.GetProxyURL(),
			Version:       s.GetVersion(),
			Integrity:     s.GetIntegrity(),
			PeerID:        fmt.Sprintf("%d", s.GetPeerID()),
			IsAdmin:       isAdminUser(s.GetUsername()),
			IsDead:        s.GetIsDead(),
			FirstContact:  s.GetFirstContact(),
			LastCheckin:   s.GetLastCheckin(),
		})
	}
	beacons, err := rpc.GetBeacons(ctx, &commonpb.Empty{})
	if err != nil {
		return nil, err
	}
	for _, b := range beacons.GetBeacons() {
		intervalSeconds, jitterPercent := beaconTiming(b.GetInterval(), b.GetJitter())
		out = append(out, sessionSnapshot{
			ExternalID:    b.GetID(),
			SessionKind:   "beacon",
			SliverName:    b.GetName(),
			Hostname:      b.GetHostname(),
			Username:      b.GetUsername(),
			OS:            b.GetOS(),
			Arch:          b.GetArch(),
			PID:           int(b.GetPID()),
			ProcessName:   b.GetFilename(),
			Transport:     b.GetTransport(),
			RemoteAddress: b.GetRemoteAddress(),
			ActiveC2:      b.GetActiveC2(),
			ProxyURL:      b.GetProxyURL(),
			Version:       b.GetVersion(),
			Integrity:     b.GetIntegrity(),
			PeerID:        "",
			IsAdmin:       isAdminUser(b.GetUsername()),
			IsDead:        b.GetIsDead(),
			FirstContact:  b.GetFirstContact(),
			LastCheckin:   b.GetLastCheckin(),
			NextCheckin:   b.GetNextCheckin(),
			Interval:      intervalSeconds,
			Jitter:        jitterPercent,
		})
	}
	return out, nil
}

func syncListeners(ctx context.Context, rpc rpcpb.SliverRPCClient) ([]listenerSnapshot, error) {
	jobs, err := rpc.GetJobs(ctx, &commonpb.Empty{})
	if err != nil {
		return nil, err
	}
	out := []listenerSnapshot{}
	for _, job := range jobs.GetActive() {
		if job == nil {
			continue
		}
		out = append(out, jobSnapshot(job))
	}
	return out, nil
}

func jobSnapshot(job *clientpb.Job) listenerSnapshot {
	domains := append([]string(nil), job.GetDomains()...)
	return listenerSnapshot{
		ExternalJobID: fmt.Sprintf("%d", job.GetID()),
		Name:          job.GetName(),
		Description:   job.GetDescription(),
		Protocol:      job.GetProtocol(),
		Port:          int(job.GetPort()),
		Domains:       domains,
		ProfileName:   job.GetProfileName(),
	}
}

func beaconTiming(intervalNS, jitterNS int64) (int64, int64) {
	if intervalNS <= 0 {
		return 0, 0
	}
	intervalSeconds := int64(time.Duration(intervalNS) / time.Second)
	if jitterNS <= 0 {
		return intervalSeconds, 0
	}
	jitterPercent := jitterNS * 100 / intervalNS
	if jitterPercent < 0 {
		jitterPercent = 0
	}
	if jitterPercent > 100 {
		jitterPercent = 100
	}
	return intervalSeconds, jitterPercent
}

func isAdminUser(username string) bool {
	u := strings.ToLower(strings.TrimSpace(username))
	return u == "root" || u == "administrator" || strings.HasSuffix(u, "\\administrator") || strings.HasSuffix(u, "/root")
}

func rpcRequest(beacon bool, externalID string) *commonpb.Request {
	req := &commonpb.Request{Timeout: 30}
	if beacon {
		req.Async = true
		req.BeaconID = externalID
	} else {
		req.SessionID = externalID
	}
	return req
}

func taskID(resp *commonpb.Response) string {
	if resp == nil || !resp.GetAsync() {
		return ""
	}
	return resp.GetTaskID()
}

func runTask(ctx context.Context, rpc rpcpb.SliverRPCClient, req request) (outcome, error) {
	beacon := strings.EqualFold(req.SessionKind, "beacon")
	r := rpcRequest(beacon, req.ExternalID)
	spec := req.Spec
	switch strings.TrimSpace(spec.Kind) {
	case "exec":
		argv := spec.Argv
		if strings.TrimSpace(spec.ShellCommand) != "" {
			if strings.EqualFold(req.TargetOS, "windows") {
				argv = []string{"cmd.exe", "/c", spec.ShellCommand}
			} else {
				argv = []string{"/bin/sh", "-c", spec.ShellCommand}
			}
		}
		if len(argv) == 0 {
			return outcome{}, errors.New("exec requires argv or shell_command")
		}
		res, err := rpc.Execute(ctx, &sliverpb.ExecuteReq{
			Path:    argv[0],
			Args:    argv[1:],
			Output:  true,
			Request: r,
		})
		if err != nil {
			return outcome{}, err
		}
		if id := taskID(res.GetResponse()); id != "" {
			return outcome{Done: false, ExternalTaskID: id}, nil
		}
		exit := int(res.GetStatus())
		return outcome{Done: true, Stdout: res.GetStdout(), Stderr: res.GetStderr(), ExitCode: &exit}, nil
	case "ls":
		res, err := rpc.Ls(ctx, &sliverpb.LsReq{Path: spec.Path, Request: r})
		if err != nil {
			return outcome{}, err
		}
		if id := taskID(res.GetResponse()); id != "" {
			return outcome{Done: false, ExternalTaskID: id}, nil
		}
		return outcome{Done: true, Stdout: []byte(formatLs(res))}, nil
	case "download":
		res, err := rpc.Download(ctx, &sliverpb.DownloadReq{
			Path: spec.Path, MaxBytes: 32 << 20, RestrictedToFile: true, Request: r,
		})
		if err != nil {
			return outcome{}, err
		}
		if id := taskID(res.GetResponse()); id != "" {
			return outcome{Done: false, ExternalTaskID: id}, nil
		}
		if !res.GetExists() {
			return outcome{}, fmt.Errorf("remote path does not exist: %s", spec.Path)
		}
		return outcome{
			Done:         true,
			ArtifactData: res.GetData(),
			FileName:     path.Base(strings.ReplaceAll(spec.Path, `\`, "/")),
			ContentType:  "application/octet-stream",
		}, nil
	case "upload":
		res, err := rpc.Upload(ctx, &sliverpb.UploadReq{
			Path: spec.Path, Data: spec.Data, Overwrite: true, Request: r,
		})
		if err != nil {
			return outcome{}, err
		}
		if id := taskID(res.GetResponse()); id != "" {
			return outcome{Done: false, ExternalTaskID: id}, nil
		}
		return outcome{Done: true, Stdout: []byte(fmt.Sprintf("wrote %d file(s) to %s", res.GetWrittenFiles(), res.GetPath()))}, nil
	case "ps":
		res, err := rpc.Ps(ctx, &sliverpb.PsReq{FullInfo: true, Request: r})
		if err != nil {
			return outcome{}, err
		}
		if id := taskID(res.GetResponse()); id != "" {
			return outcome{Done: false, ExternalTaskID: id}, nil
		}
		return outcome{Done: true, Stdout: []byte(formatPs(res))}, nil
	case "pwd":
		res, err := rpc.Pwd(ctx, &sliverpb.PwdReq{Request: r})
		if err != nil {
			return outcome{}, err
		}
		if id := taskID(res.GetResponse()); id != "" {
			return outcome{Done: false, ExternalTaskID: id}, nil
		}
		return outcome{Done: true, Stdout: []byte(res.GetPath())}, nil
	case "cd":
		res, err := rpc.Cd(ctx, &sliverpb.CdReq{Path: spec.Path, Request: r})
		if err != nil {
			return outcome{}, err
		}
		if id := taskID(res.GetResponse()); id != "" {
			return outcome{Done: false, ExternalTaskID: id}, nil
		}
		return outcome{Done: true, Stdout: []byte(res.GetPath())}, nil
	case "terminate_process":
		res, err := rpc.Terminate(ctx, &sliverpb.TerminateReq{Pid: int32(spec.Pid), Force: true, Request: r})
		if err != nil {
			return outcome{}, err
		}
		if id := taskID(res.GetResponse()); id != "" {
			return outcome{Done: false, ExternalTaskID: id}, nil
		}
		return outcome{Done: true, Stdout: []byte(fmt.Sprintf("terminated pid %d", res.GetPid()))}, nil
	case "kill_implant":
		if _, err := rpc.Kill(ctx, &sliverpb.KillReq{Request: r}); err != nil {
			return outcome{}, err
		}
		return outcome{Done: true, Stdout: []byte("kill requested")}, nil
	case "reconfigure":
		if spec.IntervalSeconds <= 0 {
			return outcome{}, errors.New("reconfigure requires a positive interval_seconds")
		}
		if spec.JitterPercent < 0 || spec.JitterPercent > 100 {
			return outcome{}, errors.New("reconfigure jitter_percent must be between 0 and 100")
		}
		intervalNS := int64(time.Duration(spec.IntervalSeconds) * time.Second)
		jitterNS := intervalNS * int64(spec.JitterPercent) / 100
		res, err := rpc.Reconfigure(ctx, &sliverpb.ReconfigureReq{
			BeaconInterval: intervalNS,
			BeaconJitter:   jitterNS,
			Request:        r,
		})
		if err != nil {
			return outcome{}, err
		}
		if id := taskID(res.GetResponse()); id != "" {
			return outcome{Done: false, ExternalTaskID: id}, nil
		}
		return outcome{Done: true, Stdout: []byte("reconfigure requested")}, nil
	default:
		return outcome{}, fmt.Errorf("unsupported task kind %q", spec.Kind)
	}
}

func cancelTask(ctx context.Context, rpc rpcpb.SliverRPCClient, req request) error {
	_, err := rpc.CancelBeaconTask(ctx, &clientpb.BeaconTask{ID: req.TaskID, BeaconID: req.ExternalID})
	return err
}

func pollTask(ctx context.Context, rpc rpcpb.SliverRPCClient, req request) (outcome, error) {
	task, err := rpc.GetBeaconTaskContent(ctx, &clientpb.BeaconTask{ID: req.TaskID, BeaconID: req.ExternalID})
	if err != nil {
		return outcome{}, err
	}
	switch strings.ToLower(task.GetState()) {
	case "pending", "sent":
		return outcome{Done: false, ExternalTaskID: req.TaskID}, nil
	case "canceled", "cancelled":
		return outcome{Done: true, ExternalTaskID: req.TaskID, Cancelled: true}, nil
	case "completed":
	default:
		return outcome{}, fmt.Errorf("unexpected beacon task state %q", task.GetState())
	}
	raw := task.GetResponse()
	switch req.Kind {
	case "exec":
		var res sliverpb.Execute
		if err := proto.Unmarshal(raw, &res); err != nil {
			return outcome{}, err
		}
		exit := int(res.GetStatus())
		return outcome{Done: true, Stdout: res.GetStdout(), Stderr: res.GetStderr(), ExitCode: &exit}, nil
	case "ls":
		var res sliverpb.Ls
		if err := proto.Unmarshal(raw, &res); err != nil {
			return outcome{}, err
		}
		return outcome{Done: true, Stdout: []byte(formatLs(&res))}, nil
	case "download":
		var res sliverpb.Download
		if err := proto.Unmarshal(raw, &res); err != nil {
			return outcome{}, err
		}
		return outcome{
			Done:         true,
			ArtifactData: res.GetData(),
			FileName:     path.Base(strings.ReplaceAll(res.GetPath(), `\`, "/")),
			ContentType:  "application/octet-stream",
		}, nil
	case "upload":
		var res sliverpb.Upload
		if err := proto.Unmarshal(raw, &res); err != nil {
			return outcome{}, err
		}
		return outcome{Done: true, Stdout: []byte(fmt.Sprintf("wrote %d file(s) to %s", res.GetWrittenFiles(), res.GetPath()))}, nil
	case "ps":
		var res sliverpb.Ps
		if err := proto.Unmarshal(raw, &res); err != nil {
			return outcome{}, err
		}
		return outcome{Done: true, Stdout: []byte(formatPs(&res))}, nil
	case "pwd", "cd":
		var res sliverpb.Pwd
		if err := proto.Unmarshal(raw, &res); err != nil {
			return outcome{}, err
		}
		return outcome{Done: true, Stdout: []byte(res.GetPath())}, nil
	case "terminate_process":
		var res sliverpb.Terminate
		if err := proto.Unmarshal(raw, &res); err != nil {
			return outcome{}, err
		}
		return outcome{Done: true, Stdout: []byte(fmt.Sprintf("terminated pid %d", res.GetPid()))}, nil
	default:
		return outcome{Done: true}, nil
	}
}

func formatLs(res *sliverpb.Ls) string {
	var b strings.Builder
	for _, f := range res.GetFiles() {
		mode := f.GetMode()
		if f.GetIsDir() {
			mode = "d" + mode
		}
		fmt.Fprintf(&b, "%-12s %12d %s %s\n", mode, f.GetSize(), time.Unix(f.GetModTime(), 0).UTC().Format(time.RFC3339), f.GetName())
	}
	return b.String()
}

func formatPs(res *sliverpb.Ps) string {
	var b strings.Builder
	for _, p := range res.GetProcesses() {
		fmt.Fprintf(&b, "%6d %6d %-16s %s\n", p.GetPid(), p.GetPpid(), p.GetOwner(), p.GetExecutable())
	}
	return b.String()
}
