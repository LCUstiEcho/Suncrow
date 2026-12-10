package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/agent/linkclient"
)

type pivotFlags struct {
	listen          *string
	tokenFile       *string
	scopeDomains    *string
	scopeCIDRs      *string
	ttl             *string
	maxConns        *int
	allowedSources  *string
	allowPublic     *bool
	next            *string
	nextTokenFile   *string
	nextFingerprint *string
	probeDirect     *bool
}

func registerPivotFlags(fs *flag.FlagSet) *pivotFlags {
	return &pivotFlags{
		listen:          fs.String("pivot-listen", envOr("SUNCROW_PIVOT_LISTEN", ""), "agent pivot listener (private IP:port; empty disables)"),
		tokenFile:       fs.String("pivot-token-file", envOr("SUNCROW_PIVOT_TOKEN_FILE", ""), "file containing this hop's pivot token (min 24 bytes)"),
		scopeDomains:    fs.String("pivot-scope-domains", envOr("SUNCROW_PIVOT_SCOPE_DOMAINS", ""), "comma-separated domains this pivot hop may reach"),
		scopeCIDRs:      fs.String("pivot-scope-cidrs", envOr("SUNCROW_PIVOT_SCOPE_CIDRS", ""), "comma-separated CIDRs this pivot hop may reach"),
		ttl:             fs.String("pivot-ttl", envOr("SUNCROW_PIVOT_TTL", "1h"), "pivot listener lifetime, e.g. 1h"),
		maxConns:        fs.Int("pivot-max-conns", envIntOr("SUNCROW_PIVOT_MAX_CONNS", 32), "maximum concurrent pivot connections"),
		allowedSources:  fs.String("pivot-allowed-sources", envOr("SUNCROW_PIVOT_ALLOWED_SOURCES", ""), "comma-separated CIDRs allowed to connect to this pivot listener"),
		allowPublic:     fs.Bool("pivot-allow-public", envBool("SUNCROW_PIVOT_ALLOW_PUBLIC", false), "allow an unspecified/public pivot bind (firewall it)"),
		next:            fs.String("pivot-next", envOr("SUNCROW_PIVOT_NEXT", ""), "host:port of the next pivot hop (empty means this agent dials targets directly)"),
		nextTokenFile:   fs.String("pivot-next-token-file", envOr("SUNCROW_PIVOT_NEXT_TOKEN_FILE", ""), "file containing the next hop's pivot token"),
		nextFingerprint: fs.String("pivot-next-fingerprint", envOr("SUNCROW_PIVOT_NEXT_FINGERPRINT", ""), "pinned sha256:<hex> certificate fingerprint of the next hop"),
		probeDirect:     fs.Bool("pivot-probe-direct", envBool("SUNCROW_PIVOT_PROBE_DIRECT", false), "probe this agent directly instead of through its pivot chain"),
	}
}

func runPivotFingerprint(args []string) error {
	fs := flag.NewFlagSet("pivot-fingerprint", flag.ExitOnError)
	dataDir := fs.String("data-dir", envOr("SUNCROW_AGENT_DATA_DIR", defaultAgentDataDir()), "agent identity/data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fingerprint, err := linkclient.PivotFingerprint(*dataDir)
	if err != nil {
		return err
	}
	fmt.Println(fingerprint)
	return nil
}

func (f *pivotFlags) options() (*linkclient.PivotOptions, error) {
	if f == nil {
		return nil, nil
	}
	listen := strings.TrimSpace(*f.listen)
	next := strings.TrimSpace(*f.next)
	listenerCfg := strings.TrimSpace(*f.tokenFile) != "" ||
		strings.TrimSpace(*f.scopeDomains) != "" ||
		strings.TrimSpace(*f.scopeCIDRs) != "" ||
		strings.TrimSpace(*f.allowedSources) != "" ||
		strings.TrimSpace(*f.ttl) != "1h" ||
		*f.maxConns != 32 ||
		*f.allowPublic
	nextCfg := strings.TrimSpace(*f.nextTokenFile) != "" ||
		strings.TrimSpace(*f.nextFingerprint) != "" ||
		*f.probeDirect
	if listen == "" && listenerCfg {
		return nil, errors.New("pivot listener options were set without --pivot-listen")
	}
	if next == "" && nextCfg {
		return nil, errors.New("pivot next-hop options were set without --pivot-next")
	}
	if listen == "" && next == "" {
		return nil, nil
	}
	opts := &linkclient.PivotOptions{
		Listen:      listen,
		AllowPublic: *f.allowPublic,
	}
	if listen != "" {
		token, err := readPivotSecret(*f.tokenFile, "SUNCROW_PIVOT_TOKEN")
		if err != nil {
			return nil, fmt.Errorf("pivot token: %w", err)
		}
		if len(token) == 0 {
			return nil, errors.New("pivot listener requires --pivot-token-file or SUNCROW_PIVOT_TOKEN")
		}
		domains, cidrs := splitCSV(*f.scopeDomains), splitCSV(*f.scopeCIDRs)
		if len(domains) == 0 && len(cidrs) == 0 {
			return nil, errors.New("pivot listener requires --pivot-scope-domains and/or --pivot-scope-cidrs")
		}
		ttl, err := time.ParseDuration(strings.TrimSpace(*f.ttl))
		if err != nil {
			return nil, fmt.Errorf("invalid --pivot-ttl: %w", err)
		}
		opts.Token = token
		opts.Domains = domains
		opts.CIDRs = cidrs
		opts.TTL = ttl
		opts.MaxConns = *f.maxConns
		opts.AllowedSources = splitCSV(*f.allowedSources)
	}
	if next != "" {
		token, err := readPivotSecret(*f.nextTokenFile, "SUNCROW_PIVOT_NEXT_TOKEN")
		if err != nil {
			return nil, fmt.Errorf("pivot next token: %w", err)
		}
		if len(token) == 0 {
			return nil, errors.New("pivot next requires --pivot-next-token-file or SUNCROW_PIVOT_NEXT_TOKEN")
		}
		if strings.TrimSpace(*f.nextFingerprint) == "" {
			return nil, errors.New("pivot next requires --pivot-next-fingerprint (printed by the next hop at startup)")
		}
		opts.Next = &linkclient.PivotNext{
			Endpoint:    next,
			Token:       token,
			Fingerprint: *f.nextFingerprint,
		}
	}
	opts.ProbeViaChain = next != "" && !*f.probeDirect
	return opts, nil
}

// serviceArgs returns only explicit non-default flags so a service command
// line stays short. Secrets must be files: a token visible in an SCM or
// systemd command line would leak to every local administrator.
func (f *pivotFlags) serviceArgs() ([]string, error) {
	if f == nil {
		return nil, nil
	}
	if *f.listen == "" && *f.next == "" {
		return nil, nil
	}
	if _, err := f.options(); err != nil {
		return nil, err
	}
	if *f.tokenFile == "" && strings.TrimSpace(os.Getenv("SUNCROW_PIVOT_TOKEN")) != "" {
		return nil, errors.New("inline pivot token cannot be embedded in a service; use --pivot-token-file")
	}
	if *f.nextTokenFile == "" && strings.TrimSpace(os.Getenv("SUNCROW_PIVOT_NEXT_TOKEN")) != "" {
		return nil, errors.New("inline pivot next token cannot be embedded in a service; use --pivot-next-token-file")
	}
	var args []string
	add := func(name, value string) {
		if strings.TrimSpace(value) != "" {
			args = append(args, name, value)
		}
	}
	add("--pivot-listen", *f.listen)
	add("--pivot-token-file", *f.tokenFile)
	add("--pivot-scope-domains", *f.scopeDomains)
	add("--pivot-scope-cidrs", *f.scopeCIDRs)
	if ttl := strings.TrimSpace(*f.ttl); ttl != "" && ttl != "1h" {
		args = append(args, "--pivot-ttl", ttl)
	}
	if *f.maxConns != 32 {
		args = append(args, "--pivot-max-conns", strconv.Itoa(*f.maxConns))
	}
	add("--pivot-allowed-sources", *f.allowedSources)
	if *f.allowPublic {
		args = append(args, "--pivot-allow-public")
	}
	add("--pivot-next", *f.next)
	add("--pivot-next-token-file", *f.nextTokenFile)
	add("--pivot-next-fingerprint", *f.nextFingerprint)
	if *f.probeDirect {
		args = append(args, "--pivot-probe-direct")
	}
	return args, nil
}

func readPivotSecret(path, inlineEnv string) ([]byte, error) {
	if path = strings.TrimSpace(path); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		token := bytes.TrimSpace(raw)
		if len(token) == 0 {
			return nil, fmt.Errorf("%s is empty", path)
		}
		return token, nil
	}
	if raw := strings.TrimSpace(os.Getenv(inlineEnv)); raw != "" {
		return []byte(raw), nil
	}
	return nil, nil
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func envIntOr(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

func envBool(key string, def bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return def
	}
	return value
}
