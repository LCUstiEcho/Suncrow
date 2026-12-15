package assetplane

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	ldapPagedResultsOID = "1.2.840.113556.1.4.319"
	ldapServerStartTLS  = "1.3.6.1.4.1.1466.20037"
	ldapResultNoSuchObj = 32
	ldapPageSize        = 500
)

type LDAPOptions struct {
	URL           string
	BaseDN        string
	BindDN        string
	Password      string
	CACertPEM     string
	ServerName    string
	Timeout       time.Duration
	ResolveDNS    bool
	MaxEntries    int
	CollectACL    bool
	CollectADCS   bool
	CollectOUGPO  bool
	GlobalCatalog bool
	ExtraDomains  []LDAPDomainTarget
}

type LDAPDomainTarget struct {
	URL    string `json:"url,omitempty"`
	BaseDN string `json:"base_dn,omitempty"`
	FQDN   string `json:"fqdn,omitempty"`
}

func fqdnToDN(fqdn string) string {
	fqdn = strings.Trim(strings.TrimSpace(fqdn), ".")
	if fqdn == "" {
		return ""
	}
	labels := strings.Split(fqdn, ".")
	parts := make([]string, 0, len(labels))
	for _, label := range labels {
		label = strings.TrimSpace(label)
		if label != "" {
			parts = append(parts, "DC="+label)
		}
	}
	return strings.Join(parts, ",")
}

func normalizeLDAPDomainTarget(rawURL, rawBaseDN, rawFQDN string) (LDAPDomainTarget, bool) {
	target := LDAPDomainTarget{
		URL:    strings.TrimSpace(rawURL),
		BaseDN: strings.TrimSpace(rawBaseDN),
		FQDN:   strings.ToLower(strings.Trim(strings.TrimSpace(rawFQDN), ".")),
	}
	if target.URL != "" && !strings.Contains(target.URL, "://") {
		target.URL = "ldaps://" + target.URL
	}
	if target.BaseDN == "" && target.FQDN != "" {
		target.BaseDN = fqdnToDN(target.FQDN)
	}
	if target.FQDN == "" && target.BaseDN != "" {
		target.FQDN = dnToFQDN(target.BaseDN)
	}
	if target.BaseDN == "" {
		return LDAPDomainTarget{}, false
	}
	return target, true
}

func parseLDAPDomainEntry(value any) (LDAPDomainTarget, bool) {
	switch v := value.(type) {
	case string:
		raw := strings.TrimSpace(v)
		if raw == "" {
			return LDAPDomainTarget{}, false
		}
		if strings.Contains(raw, "|") {
			parts := strings.SplitN(raw, "|", 2)
			first, second := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			if strings.Contains(first, "://") {
				return normalizeLDAPDomainTarget(first, second, "")
			}
			if strings.Contains(first, "://") || (strings.Contains(strings.ToUpper(first), "DC=") && !strings.Contains(second, "DC=")) {
				return normalizeLDAPDomainTarget("", first, second)
			}
			return normalizeLDAPDomainTarget("", second, first)
		}
		if strings.Contains(raw, "://") {
			u, err := url.Parse(raw)
			if err != nil {
				return LDAPDomainTarget{}, false
			}
			base := strings.TrimPrefix(strings.TrimSpace(u.Path), "/")
			return normalizeLDAPDomainTarget(raw, base, "")
		}
		if strings.Contains(strings.ToUpper(raw), "DC=") {
			return normalizeLDAPDomainTarget("", raw, "")
		}
		return normalizeLDAPDomainTarget("", "", raw)
	case map[string]any:
		return normalizeLDAPDomainTarget(
			stringValue(v["url"]),
			stringValue(v["base_dn"]),
			firstNonEmptyValue(v["fqdn"], v["domain"]),
		)
	case LDAPDomainTarget:
		return normalizeLDAPDomainTarget(v.URL, v.BaseDN, v.FQDN)
	default:
		return LDAPDomainTarget{}, false
	}
}

func parseLDAPDomainTargets(config map[string]any, defaultURL string) []LDAPDomainTarget {
	out := make([]LDAPDomainTarget, 0, 4)
	seen := map[string]bool{}
	add := func(raw any) {
		target, ok := parseLDAPDomainEntry(raw)
		if !ok {
			return
		}
		if target.URL == "" {
			target.URL = defaultURL
		}
		key := strings.ToLower(target.URL + "|" + target.BaseDN)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, target)
	}
	for _, key := range []string{"domains", "extra_domains"} {
		raw, ok := config[key]
		if !ok || raw == nil {
			continue
		}
		switch list := raw.(type) {
		case []any:
			for _, item := range list {
				add(item)
			}
		case []string:
			for _, item := range list {
				add(item)
			}
		case string:
			for _, part := range strings.FieldsFunc(list, func(r rune) bool {
				return r == '\n' || r == ';'
			}) {
				add(part)
			}
		default:
			add(raw)
		}
	}
	return out
}

func firstNonEmptyValue(values ...any) string {
	for _, value := range values {
		if text := strings.TrimSpace(stringValue(value)); text != "" {
			return text
		}
	}
	return ""
}

func ParseLDAPOptions(src SourceRuntime) (LDAPOptions, error) {
	rawURL := strings.TrimSpace(stringValue(src.Config["url"]))
	if rawURL == "" {
		rawURL = strings.TrimSpace(stringValue(src.Config["server"]))
	}
	if rawURL == "" {
		return LDAPOptions{}, errors.New("ad_directory config.url is required (ldaps://host:636)")
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "ldaps://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return LDAPOptions{}, errors.New("ad_directory config.url is invalid")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "ldaps" && scheme != "ldap" {
		return LDAPOptions{}, errors.New("ad_directory config.url must use ldaps:// (or ldap:// with StartTLS)")
	}
	port := u.Port()
	globalCatalog := boolValue(src.Config["use_global_catalog"]) || boolValue(src.Config["global_catalog"])
	if port == "" {
		if globalCatalog && scheme == "ldaps" {
			port = "3269"
		} else if globalCatalog {
			port = "3268"
		} else if scheme == "ldaps" {
			port = "636"
		} else {
			port = "389"
		}
	}
	timeout := time.Duration(intValue(src.Config["timeout_seconds"], 20)) * time.Second
	if timeout < 3*time.Second {
		timeout = 3 * time.Second
	}
	if timeout > 2*time.Minute {
		timeout = 2 * time.Minute
	}
	bindDN := strings.TrimSpace(stringValue(src.Config["bind_dn"]))
	if bindDN == "" {
		bindDN = strings.TrimSpace(src.Credentials["bind_dn"])
	}
	password := src.Credentials["password"]
	if bindDN == "" || password == "" {
		return LDAPOptions{}, errors.New("AD bind_dn and password are required")
	}
	if strings.TrimSpace(stringValue(src.Config["start_tls"])) == "false" && scheme == "ldap" {
		return LDAPOptions{}, errors.New("plain LDAP without StartTLS is not allowed")
	}
	maxEntries := intValue(src.Config["max_entries"], 100000)
	if maxEntries <= 0 {
		maxEntries = 100000
	}
	if maxEntries > 500000 {
		maxEntries = 500000
	}
	normalizedURL := scheme + "://" + net.JoinHostPort(u.Hostname(), port)
	return LDAPOptions{
		URL:           normalizedURL,
		BaseDN:        strings.TrimSpace(stringValue(src.Config["base_dn"])),
		BindDN:        bindDN,
		Password:      password,
		CACertPEM:     stringValue(src.Config["ca_cert_pem"]),
		ServerName:    strings.TrimSpace(stringValue(src.Config["server_name"])),
		Timeout:       timeout,
		ResolveDNS:    boolValue(src.Config["resolve_dns"]),
		MaxEntries:    maxEntries,
		CollectACL:    boolDefault(src.Config["collect_acl"], true),
		CollectADCS:   boolDefault(src.Config["collect_adcs"], true),
		CollectOUGPO:  boolDefault(src.Config["collect_ou_gpo"], true),
		GlobalCatalog: globalCatalog,
		ExtraDomains:  parseLDAPDomainTargets(src.Config, normalizedURL),
	}, nil
}

type ldapControl struct {
	OID      string
	Critical bool
	Value    []byte
}

type ldapMessage struct {
	ID       int
	Op       byte
	Value    []byte
	Controls []ldapControl
}

type ldapClient struct {
	conn      net.Conn
	rd        *bufio.Reader
	nextID    int
	timeout   time.Duration
	maxEntry  int
	entryRead int
}

func dialLDAP(ctx context.Context, opts LDAPOptions) (*ldapClient, error) {
	u, err := url.Parse(opts.URL)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: opts.Timeout, KeepAlive: 30 * time.Second}
	serverName := opts.ServerName
	if serverName == "" {
		serverName = u.Hostname()
	}
	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: serverName,
	}
	if strings.TrimSpace(opts.CACertPEM) != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(opts.CACertPEM)) {
			return nil, errors.New("ad_directory config.ca_cert_pem contains no certificate")
		}
		tlsConfig.RootCAs = pool
	}

	var conn net.Conn
	if strings.EqualFold(u.Scheme, "ldaps") {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsConfig}
		conn, err = tlsDialer.DialContext(ctx, "tcp", u.Host)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", u.Host)
	}
	if err != nil {
		return nil, err
	}
	client := &ldapClient{
		conn:     conn,
		rd:       bufio.NewReaderSize(conn, 16*1024),
		timeout:  opts.Timeout,
		maxEntry: opts.MaxEntries,
	}
	cleanup := func(cause error) (*ldapClient, error) {
		_ = conn.Close()
		return nil, cause
	}

	if strings.EqualFold(u.Scheme, "ldap") {
		if err := client.startTLS(tlsConfig); err != nil {
			return cleanup(err)
		}
	}
	if err := client.bind(opts.BindDN, opts.Password); err != nil {
		return cleanup(err)
	}
	return client, nil
}

func (c *ldapClient) close() {
	if c != nil && c.conn != nil {
		_ = c.conn.Close()
	}
}

func (c *ldapClient) setDeadline() {
	_ = c.conn.SetDeadline(time.Now().Add(c.timeout))
}

func (c *ldapClient) nextMessageID() int {
	c.nextID++
	if c.nextID <= 0 {
		c.nextID = 1
	}
	return c.nextID
}

func encodeLDAPControls(controls []ldapControl) []byte {
	if len(controls) == 0 {
		return nil
	}
	inner := make([]byte, 0)
	for _, control := range controls {
		parts := [][]byte{berOctet(control.OID)}
		if control.Critical {
			parts = append(parts, berBool(true))
		}
		if len(control.Value) > 0 {
			parts = append(parts, berBytes(control.Value))
		}
		inner = append(inner, berSeq(parts...)...)
	}
	return berTLV(0xa0, inner)
}

func (c *ldapClient) writeMessage(id int, op []byte, controls ...ldapControl) error {
	parts := [][]byte{berInt(id), op}
	if encoded := encodeLDAPControls(controls); len(encoded) > 0 {
		parts = append(parts, encoded)
	}
	message := berSeq(parts...)
	c.setDeadline()
	_, err := c.conn.Write(message)
	return err
}

func (c *ldapClient) readMessage() (*ldapMessage, error) {
	c.setDeadline()
	tag, frame, err := readBER(c.rd)
	if err != nil {
		return nil, err
	}
	if tag != berTagSequence {
		return nil, fmt.Errorf("ldap: unexpected message tag 0x%02x", tag)
	}
	msg := &ldapMessage{}
	t, v, rest, err := berNext(frame)
	if err != nil {
		return nil, err
	}
	id, err := berDecodeInt(t, v)
	if err != nil {
		return nil, err
	}
	msg.ID = int(id)
	t, v, rest, err = berNext(rest)
	if err != nil {
		return nil, err
	}
	msg.Op = t
	msg.Value = v
	if len(rest) > 0 {
		ct, cv, _, err := berNext(rest)
		if err != nil {
			return nil, err
		}
		if ct == 0xa0 {
			controls, err := parseLDAPControls(cv)
			if err != nil {
				return nil, err
			}
			msg.Controls = controls
		}
	}
	return msg, nil
}

func parseLDAPControls(raw []byte) ([]ldapControl, error) {
	out := make([]ldapControl, 0)
	for len(raw) > 0 {
		tag, value, rest, err := berNext(raw)
		if err != nil {
			return nil, err
		}
		raw = rest
		if tag == 0xa0 {
			nested, err := parseLDAPControls(value)
			if err != nil {
				return nil, err
			}
			out = append(out, nested...)
			continue
		}
		if tag != berTagSequence {
			continue
		}
		control, err := parseLDAPControl(value)
		if err != nil {
			return nil, err
		}
		out = append(out, control)
	}
	return out, nil
}

func parseLDAPControl(raw []byte) (ldapControl, error) {
	control := ldapControl{}
	t, v, rest, err := berNext(raw)
	if err != nil || t != berTagOctetString {
		return control, errors.New("ldap: malformed control OID")
	}
	control.OID = string(v)
	for len(rest) > 0 {
		t, v, rest, err = berNext(rest)
		if err != nil {
			return control, err
		}
		switch t {
		case berTagBoolean:
			control.Critical = berDecodeBool(v)
		case berTagOctetString:
			control.Value = append([]byte(nil), v...)
		}
	}
	return control, nil
}

func ldapResult(opValue []byte) (int, string, error) {
	tag, value, rest, err := berNext(opValue)
	if err != nil {
		return 0, "", err
	}
	if tag != berTagEnumerated {
		return 0, "", fmt.Errorf("ldap: expected result code tag, got 0x%02x", tag)
	}
	code, err := berDecodeInt(tag, value)
	if err != nil {
		return 0, "", err
	}
	diagnostic := ""
	if len(rest) > 0 {
		_, _, afterMatched, err := berNext(rest)
		if err == nil {
			dt, dv, _, _ := berNext(afterMatched)
			if dt != berTagOctetString {
				return int(code), "", nil
			}
			diagnostic = string(dv)
		}
	}
	return int(code), diagnostic, nil
}

func (c *ldapClient) bind(bindDN, password string) error {
	id := c.nextMessageID()
	op := berTLV(0x60, berConcat(
		berInt(3),
		berOctet(bindDN),
		berTLV(0x80, []byte(password)),
	))
	if err := c.writeMessage(id, op); err != nil {
		return err
	}
	for {
		msg, err := c.readMessage()
		if err != nil {
			return err
		}
		if msg.ID != id || msg.Op != 0x61 {
			continue
		}
		code, diagnostic, err := ldapResult(msg.Value)
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("ldap bind failed (code %d): %s", code, diagnostic)
		}
		return nil
	}
}

func (c *ldapClient) startTLS(config *tls.Config) error {
	id := c.nextMessageID()
	op := berTLV(0x77, berTLV(0x80, []byte(ldapServerStartTLS)))
	if err := c.writeMessage(id, op); err != nil {
		return err
	}
	for {
		msg, err := c.readMessage()
		if err != nil {
			return err
		}
		if msg.ID != id || msg.Op != 0x78 {
			continue
		}
		code, diagnostic, err := ldapResult(msg.Value)
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("ldap StartTLS failed (code %d): %s", code, diagnostic)
		}
		break
	}
	tlsConn := tls.Client(c.conn, config)
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("ldap StartTLS handshake: %w", err)
	}
	c.conn = tlsConn
	c.rd = bufio.NewReaderSize(tlsConn, 16*1024)
	return nil
}

func ldapEscapeFilter(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		ch := v[i]
		switch ch {
		case 0, '(', ')', '*', '\\':
			fmt.Fprintf(&b, "\\%02x", ch)
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func filterPresent(attr string) []byte {
	return berTLV(0x87, []byte(attr))
}

func filterEqual(attr, value string) []byte {
	return berTLV(0xa3, berConcat(berOctet(attr), berOctet(ldapEscapeFilter(value))))
}

func filterAnd(filters ...[]byte) []byte {
	return berTLV(0xa0, berConcat(filters...))
}

func filterNot(filter []byte) []byte {
	return berTLV(0xa2, filter)
}

type ldapEntry struct {
	DN    string
	Attrs map[string][]string
}

func (e ldapEntry) first(name string) string {
	values := e.Attrs[strings.ToLower(name)]
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (e ldapEntry) all(name string) []string {
	return append([]string(nil), e.Attrs[strings.ToLower(name)]...)
}

func parseSearchEntry(value []byte) (*ldapEntry, error) {
	tag, dn, rest, err := berNext(value)
	if err != nil || tag != berTagOctetString {
		return nil, errors.New("ldap: malformed search entry")
	}
	tag, attrsRaw, _, err := berNext(rest)
	if err != nil || tag != berTagSequence {
		return nil, errors.New("ldap: malformed search attributes")
	}
	entry := &ldapEntry{DN: string(dn), Attrs: map[string][]string{}}
	for len(attrsRaw) > 0 {
		t, partial, next, err := berNext(attrsRaw)
		if err != nil {
			return nil, err
		}
		attrsRaw = next
		if t != berTagSequence {
			continue
		}
		at, av, ar, err := berNext(partial)
		if err != nil || at != berTagOctetString {
			continue
		}
		name := strings.ToLower(string(av))
		vt, vv, _, err := berNext(ar)
		if err != nil || (vt != berTagSet && vt != berTagSequence) {
			continue
		}
		for len(vv) > 0 {
			ot, ov, on, err := berNext(vv)
			if err != nil {
				break
			}
			vv = on
			if ot == berTagOctetString {
				entry.Attrs[name] = append(entry.Attrs[name], string(ov))
			}
		}
	}
	return entry, nil
}

func pagedControl(cookie []byte, size int) ldapControl {
	value := berSeq(berInt(size), berBytes(cookie))
	return ldapControl{OID: ldapPagedResultsOID, Critical: false, Value: value}
}

func parsePagedCookie(msg *ldapMessage) []byte {
	for _, control := range msg.Controls {
		if control.OID != ldapPagedResultsOID || len(control.Value) == 0 {
			continue
		}
		_, seq, _, err := berNext(control.Value)
		if err != nil {
			return nil
		}
		_, _, rest, err := berNext(seq)
		if err != nil {
			return nil
		}
		tag, cookie, _, err := berNext(rest)
		if err != nil || tag != berTagOctetString {
			return nil
		}
		return cookie
	}
	return nil
}

func (c *ldapClient) search(ctx context.Context, base string, scope int, filter []byte, attrs []string, allowNoSuchObject bool, paging bool) ([]ldapEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []ldapEntry
	var cookie []byte
	for page := 0; page < 2000; page++ {
		id := c.nextMessageID()
		attrParts := make([][]byte, 0, len(attrs))
		for _, attr := range attrs {
			attrParts = append(attrParts, berOctet(attr))
		}
		body := berConcat(
			berOctet(base),
			berEnum(scope),
			berEnum(0),
			berInt(0),
			berInt(int(c.timeout.Seconds())),
			berBool(false),
			filter,
			berSeq(attrParts...),
		)
		op := berTLV(0x63, body)
		var controls []ldapControl
		if paging {
			controls = append(controls, pagedControl(cookie, ldapPageSize))
		}
		if err := c.writeMessage(id, op, controls...); err != nil {
			return nil, err
		}
		pageEntries := 0
		var done *ldapMessage
		for {
			msg, err := c.readMessage()
			if err != nil {
				return nil, err
			}
			if msg.ID != id {
				continue
			}
			switch msg.Op {
			case 0x64:
				entry, err := parseSearchEntry(msg.Value)
				if err != nil {
					return nil, err
				}
				c.entryRead++
				if c.entryRead > c.maxEntry {
					return nil, fmt.Errorf("ldap search exceeded max_entries (%d); increase max_entries or narrow the directory", c.maxEntry)
				}
				out = append(out, *entry)
				pageEntries++
			case 0x65:
				done = msg
			case 0x78:
				code, diagnostic, err := ldapResult(msg.Value)
				if err != nil {
					return nil, err
				}
				return nil, fmt.Errorf("ldap search failed (code %d): %s", code, diagnostic)
			}
			if done != nil {
				break
			}
		}
		code, diagnostic, err := ldapResult(done.Value)
		if err != nil {
			return nil, err
		}
		if code == ldapResultNoSuchObj && allowNoSuchObject {
			return out, nil
		}
		if code != 0 {
			return nil, fmt.Errorf("ldap search failed (code %d): %s", code, diagnostic)
		}
		if !paging {
			return out, nil
		}
		cookie = parsePagedCookie(done)
		if len(cookie) == 0 {
			return out, nil
		}
		if pageEntries == 0 {
			return nil, errors.New("ldap paged search returned no entries with a non-empty cookie")
		}
	}
	return nil, errors.New("ldap search exceeded pagination limit")
}

func dnToFQDN(dn string) string {
	parts := strings.Split(dn, ",")
	var labels []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if len(part) < 3 || !strings.EqualFold(part[:3], "DC=") {
			continue
		}
		labels = append(labels, strings.ToLower(unescapeDNRDN(part[3:])))
	}
	return strings.Join(labels, ".")
}

func dnFirstCN(dn string) string {
	if idx := strings.IndexByte(dn, ','); idx >= 0 {
		dn = dn[:idx]
	}
	dn = strings.TrimSpace(dn)
	if idx := strings.IndexByte(dn, '='); idx >= 0 {
		return unescapeDNRDN(dn[idx+1:])
	}
	return unescapeDNRDN(dn)
}

func unescapeDNRDN(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			if i+2 < len(v) {
				if parsed, err := strconv.ParseUint(v[i+1:i+3], 16, 8); err == nil {
					b.WriteByte(byte(parsed))
					i += 2
					continue
				}
			}
			i++
			b.WriteByte(v[i])
			continue
		}
		b.WriteByte(v[i])
	}
	return b.String()
}

func parseObjectGUID(raw string) string {
	b := []byte(raw)
	if len(b) != 16 {
		return strings.TrimSpace(raw)
	}
	d1 := binary.LittleEndian.Uint32(b[0:4])
	d2 := binary.LittleEndian.Uint16(b[4:6])
	d3 := binary.LittleEndian.Uint16(b[6:8])
	return fmt.Sprintf("%08x-%04x-%04x-%02x%02x-%02x%02x%02x%02x%02x%02x",
		d1, d2, d3, b[8], b[9], b[10], b[11], b[12], b[13], b[14], b[15])
}

func parseSID(raw string) string {
	b := []byte(raw)
	if len(b) < 8 {
		return strings.TrimSpace(raw)
	}
	revision := int(b[0])
	count := int(b[1])
	if len(b) < 8+count*4 {
		return strings.TrimSpace(raw)
	}
	var authority uint64
	for i := 2; i < 8; i++ {
		authority = authority<<8 | uint64(b[i])
	}
	parts := []string{fmt.Sprintf("S-%d-%d", revision, authority)}
	for i := 0; i < count; i++ {
		sub := binary.LittleEndian.Uint32(b[8+i*4 : 12+i*4])
		parts = append(parts, strconv.FormatUint(uint64(sub), 10))
	}
	return strings.Join(parts, "-")
}

func sidRID(sid string) uint32 {
	idx := strings.LastIndexByte(sid, '-')
	if idx < 0 || idx == len(sid)-1 {
		return 0
	}
	v, _ := strconv.ParseUint(sid[idx+1:], 10, 32)
	return uint32(v)
}

func parseLDAPInt(raw string) int64 {
	v, _ := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return v
}

func delegationFromUAC(uac int64, allowedToDelegate []string) []string {
	var out []string
	if uac&0x80000 != 0 {
		out = append(out, "unconstrained")
	}
	if uac&0x1000000 != 0 {
		out = append(out, "protocol_transition")
	}
	if len(allowedToDelegate) > 0 {
		out = append(out, "constrained")
	}
	return out
}

func isPrivilegedGroupName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "domain admins", "enterprise admins", "schema admins", "administrators", "account operators",
		"server operators", "backup operators", "print operators", "dnsadmins":
		return true
	}
	return false
}

func rootDSE(ctx context.Context, client *ldapClient) (ldapEntry, error) {
	entries, err := client.search(ctx, "", 0, filterPresent("objectClass"), []string{
		"defaultNamingContext", "rootDomainNamingContext", "configurationNamingContext",
		"dnsHostName", "supportedControl", "forestFunctionality", "domainFunctionality",
	}, false, false)
	if err != nil {
		return ldapEntry{}, err
	}
	if len(entries) == 0 {
		return ldapEntry{}, errors.New("ldap RootDSE returned no entry")
	}
	return entries[0], nil
}

func supportsPaging(entry ldapEntry) bool {
	for _, value := range entry.all("supportedControl") {
		if value == ldapPagedResultsOID {
			return true
		}
	}
	return false
}

func connectAD(ctx context.Context, src SourceRuntime) (*ldapClient, LDAPOptions, ldapEntry, error) {
	opts, err := ParseLDAPOptions(src)
	if err != nil {
		return nil, opts, ldapEntry{}, err
	}
	client, err := dialLDAP(ctx, opts)
	if err != nil {
		return nil, opts, ldapEntry{}, err
	}
	dse, err := rootDSE(ctx, client)
	if err != nil {
		client.close()
		return nil, opts, ldapEntry{}, err
	}
	return client, opts, dse, nil
}

func TestAD(ctx context.Context, src SourceRuntime) (map[string]any, error) {
	client, opts, dse, err := connectAD(ctx, src)
	if err != nil {
		return nil, err
	}
	defer client.close()
	base := opts.BaseDN
	if base == "" {
		base = dse.first("defaultNamingContext")
	}
	if base == "" {
		return nil, errors.New("AD server did not expose defaultNamingContext; set config.base_dn")
	}
	entries, err := client.search(ctx, base, 0, filterPresent("objectClass"), []string{"name", "objectSid"}, false, false)
	if err != nil {
		return nil, err
	}
	domainName := dnToFQDN(base)
	if len(entries) > 0 {
		if name := entries[0].first("name"); name != "" {
			domainName = name
		}
	}
	return map[string]any{
		"domain":      domainName,
		"base_dn":     base,
		"forest_root": dnToFQDN(dse.first("rootDomainNamingContext")),
		"dns_host":    dse.first("dnsHostName"),
		"paging":      supportsPaging(dse),
	}, nil
}

func collectADLegacy(ctx context.Context, src SourceRuntime, full bool) (*ADSnapshot, error) {
	started := time.Now().UTC()
	client, opts, dse, err := connectAD(ctx, src)
	if err != nil {
		return nil, err
	}
	defer client.close()
	paging := supportsPaging(dse)
	baseDN := strings.TrimSpace(opts.BaseDN)
	if baseDN == "" {
		baseDN = dse.first("defaultNamingContext")
	}
	if baseDN == "" {
		return nil, errors.New("AD server did not expose defaultNamingContext; set config.base_dn")
	}
	forestRootDN := dse.first("rootDomainNamingContext")
	if forestRootDN == "" {
		forestRootDN = baseDN
	}
	configDN := dse.first("configurationNamingContext")
	domainFQDN := dnToFQDN(baseDN)
	forestRoot := dnToFQDN(forestRootDN)
	if forestRoot == "" {
		forestRoot = domainFQDN
	}
	if domainFQDN == "" {
		return nil, errors.New("could not derive domain FQDN from base_dn")
	}

	snapshot := &ADSnapshot{
		Full:            full,
		Complete:        true,
		StartedAt:       started,
		Domains:         make([]ADDomain, 0, 4),
		Computers:       make([]ADComputer, 0, 128),
		Users:           make([]ADUser, 0, 128),
		Groups:          make([]ADGroup, 0, 64),
		ACLs:            make([]ADACLEntry, 0),
		ADCSAuthorities: make([]ADCSAuthority, 0),
		ADCSTemplates:   make([]ADCSTemplate, 0),
		OUs:             make([]ADOU, 0),
		GPOs:            make([]ADGPO, 0),
		Capabilities:    make([]CapabilityResult, 0, 4),
	}

	domainEntries, err := client.search(ctx, baseDN, 0, filterPresent("objectClass"), []string{
		"name", "objectGUID", "objectSid", "dnsHostName",
	}, false, paging)
	if err != nil {
		return nil, fmt.Errorf("AD domain lookup: %w", err)
	}
	if len(domainEntries) == 0 {
		return nil, errors.New("AD domain object not found at base_dn")
	}
	domainEntry := domainEntries[0]
	domainSID := parseSID(domainEntry.first("objectSid"))
	netbios := domainNetBIOS(ctx, client, configDN, baseDN, paging)
	snapshot.Forest = &ADForest{
		RootDomain: forestRoot,
		Name:       dnFirstCN(baseDN),
		SID:        domainSID,
	}
	snapshot.Domains = append(snapshot.Domains, ADDomain{
		FQDN:             domainFQDN,
		NetBIOS:          netbios,
		SID:              domainSID,
		ForestRootDomain: forestRoot,
		Extra: map[string]any{
			"base_dn": baseDN,
			"dns":     domainEntry.first("dnsHostName"),
		},
	})

	if configDN != "" {
		trusts, err := client.search(ctx, "CN=System,"+baseDN, 2, filterEqual("objectClass", "trustedDomain"), []string{
			"trustPartner", "flatName", "trustDirection", "trustType", "trustAttributes", "securityIdentifier",
		}, true, paging)
		if err != nil {
			return nil, fmt.Errorf("AD trusts lookup: %w", err)
		}
		for _, entry := range trusts {
			partner := strings.ToLower(strings.TrimSpace(entry.first("trustPartner")))
			if partner == "" {
				continue
			}
			attrs := parseLDAPInt(entry.first("trustAttributes"))
			snapshot.Domains = append(snapshot.Domains, ADDomain{
				FQDN:            partner,
				NetBIOS:         entry.first("flatName"),
				SID:             parseSID(entry.first("securityIdentifier")),
				IsTrust:         true,
				TrustPartner:    partner,
				TrustDirection:  trustDirection(entry.first("trustDirection")),
				TrustType:       trustType(entry.first("trustType")),
				TrustAttributes: fmt.Sprintf("0x%x", attrs),
				TrustTransitive: attrs&0x8 != 0 || attrs&0x20 != 0,
				TrustSelective:  attrs&0x10 != 0,
				TrustSIDFilter:  attrs&0x4 != 0,
				Extra: map[string]any{
					"trusted_by": domainFQDN,
				},
			})
		}
	}

	computerAttrs := []string{
		"objectGUID", "objectSid", "sAMAccountName", "dNSHostName", "name", "operatingSystem",
		"operatingSystemVersion", "userAccountControl", "memberOf", "servicePrincipalName",
		"msDS-AllowedToDelegateTo", "whenChanged",
	}
	computerEntries, err := client.search(ctx, baseDN, 2,
		filterAnd(filterEqual("objectClass", "computer"), filterNot(filterEqual("isDeleted", "TRUE"))),
		computerAttrs, false, paging)
	if err != nil {
		return nil, fmt.Errorf("AD computers lookup: %w", err)
	}
	for _, entry := range computerEntries {
		uac := parseLDAPInt(entry.first("userAccountControl"))
		spns := entry.all("servicePrincipalName")
		fqdn := strings.TrimSpace(entry.first("dNSHostName"))
		name := strings.TrimSpace(entry.first("name"))
		sam := strings.TrimSuffix(strings.TrimSpace(entry.first("sAMAccountName")), "$")
		if fqdn == "" && name != "" {
			fqdn = name + "." + domainFQDN
		}
		if name == "" {
			name = sam
		}
		if name == "" && fqdn != "" {
			name = strings.Split(fqdn, ".")[0]
		}
		isDC := uac&0x2000 != 0
		if !isDC {
			for _, spn := range spns {
				if strings.HasPrefix(strings.ToLower(spn), "ldap/") {
					isDC = true
					break
				}
			}
		}
		roles := make([]string, 0, 2)
		if isDC {
			roles = append(roles, "domain_controller")
		}
		for _, spn := range spns {
			lower := strings.ToLower(spn)
			switch {
			case strings.HasPrefix(lower, "mssqlsvc/"):
				roles = appendUnique(roles, "sql_server")
			case strings.HasPrefix(lower, "exchange") || strings.HasPrefix(lower, "smtp/"):
				roles = appendUnique(roles, "exchange")
			}
		}
		ipAddresses := []string{}
		if opts.ResolveDNS && fqdn != "" {
			lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			addrs, _ := net.DefaultResolver.LookupHost(lookupCtx, fqdn)
			cancel()
			for _, addr := range addrs {
				if net.ParseIP(addr) != nil {
					ipAddresses = appendUnique(ipAddresses, addr)
				}
			}
		}
		allowed := entry.all("msDS-AllowedToDelegateTo")
		extra := map[string]any{
			"distinguished_name": entry.DN,
			"uac":                uac,
			"when_changed":       entry.first("whenChanged"),
		}
		if len(allowed) > 0 {
			extra["allowed_to_delegate_to"] = allowed
		}
		snapshot.Computers = append(snapshot.Computers, ADComputer{
			ObjectGUID:         parseObjectGUID(entry.first("objectGUID")),
			ObjectSID:          parseSID(entry.first("objectSid")),
			SAMAccountName:     sam,
			Hostname:           name,
			FQDN:               strings.ToLower(fqdn),
			OperatingSystem:    strings.TrimSpace(entry.first("operatingSystem")),
			OperatingSystemVer: strings.TrimSpace(entry.first("operatingSystemVersion")),
			IPAddresses:        ipAddresses,
			Roles:              roles,
			IsDomainController: isDC,
			AccountEnabled:     uac&0x0002 == 0,
			UAC:                uac,
			Delegation:         delegationFromUAC(uac, allowed),
			SPNs:               spns,
			MemberOfDNs:        entry.all("memberOf"),
			Extra:              extra,
		})
	}

	userAttrs := []string{
		"objectGUID", "objectSid", "sAMAccountName", "userPrincipalName", "displayName",
		"userAccountControl", "memberOf", "servicePrincipalName", "mail", "title", "department",
		"msDS-AllowedToDelegateTo", "lastLogonTimestamp", "pwdLastSet", "whenChanged",
	}
	userEntries, err := client.search(ctx, baseDN, 2,
		filterAnd(filterEqual("objectClass", "user"), filterNot(filterEqual("objectClass", "computer"))),
		userAttrs, false, paging)
	if err != nil {
		return nil, fmt.Errorf("AD users lookup: %w", err)
	}
	for _, entry := range userEntries {
		uac := parseLDAPInt(entry.first("userAccountControl"))
		sid := parseSID(entry.first("objectSid"))
		memberOf := entry.all("memberOf")
		groupNames := make([]string, 0, len(memberOf))
		roles := make([]string, 0, 2)
		isAdmin := sidRID(sid) == 500
		for _, dn := range memberOf {
			groupName := dnFirstCN(dn)
			if groupName == "" {
				continue
			}
			groupNames = appendUnique(groupNames, groupName)
			if isPrivilegedGroupName(groupName) {
				isAdmin = true
				roles = appendUnique(roles, groupName)
			}
		}
		spns := entry.all("servicePrincipalName")
		subtype := "user"
		if len(spns) > 0 {
			subtype = "service_account"
		}
		allowed := entry.all("msDS-AllowedToDelegateTo")
		extra := map[string]any{
			"distinguished_name": entry.DN,
			"uac":                uac,
			"last_logon":         entry.first("lastLogonTimestamp"),
			"pwd_last_set":       entry.first("pwdLastSet"),
			"when_changed":       entry.first("whenChanged"),
		}
		if len(spns) > 0 {
			extra["service_principal_names"] = spns
		}
		if len(allowed) > 0 {
			extra["allowed_to_delegate_to"] = allowed
		}
		snapshot.Users = append(snapshot.Users, ADUser{
			ObjectGUID:     parseObjectGUID(entry.first("objectGUID")),
			ObjectSID:      sid,
			SAMAccountName: strings.TrimSpace(entry.first("sAMAccountName")),
			UPN:            strings.ToLower(strings.TrimSpace(entry.first("userPrincipalName"))),
			DisplayName:    strings.TrimSpace(entry.first("displayName")),
			Email:          strings.TrimSpace(entry.first("mail")),
			Title:          strings.TrimSpace(entry.first("title")),
			Department:     strings.TrimSpace(entry.first("department")),
			Subtype:        subtype,
			AccountEnabled: uac&0x0002 == 0,
			UAC:            uac,
			Delegation:     delegationFromUAC(uac, allowed),
			IsAdmin:        isAdmin,
			Roles:          roles,
			MemberOfDNs:    memberOf,
			SPNs:           spns,
			GroupNames:     groupNames,
			Extra:          extra,
		})
	}

	groupAttrs := []string{
		"objectGUID", "objectSid", "sAMAccountName", "cn", "name", "description", "groupType",
		"member", "whenChanged",
	}
	groupEntries, err := client.search(ctx, baseDN, 2, filterEqual("objectClass", "group"), groupAttrs, false, paging)
	if err != nil {
		return nil, fmt.Errorf("AD groups lookup: %w", err)
	}
	for _, entry := range groupEntries {
		sid := parseSID(entry.first("objectSid"))
		name := strings.TrimSpace(entry.first("cn"))
		if name == "" {
			name = strings.TrimSpace(entry.first("name"))
		}
		snapshot.Groups = append(snapshot.Groups, ADGroup{
			ObjectGUID:     parseObjectGUID(entry.first("objectGUID")),
			ObjectSID:      sid,
			SAMAccountName: strings.TrimSpace(entry.first("sAMAccountName")),
			DisplayName:    name,
			Description:    strings.TrimSpace(entry.first("description")),
			IsAdmin:        isPrivilegedGroupName(name) || isPrivilegedGroupRID(sidRID(sid)),
			MemberDNs:      entry.all("member"),
			Extra: map[string]any{
				"distinguished_name": entry.DN,
				"group_type":         entry.first("groupType"),
				"when_changed":       entry.first("whenChanged"),
			},
		})
	}

	if opts.CollectACL {
		snapshot.Capabilities = append(snapshot.Capabilities, collectADACLs(ctx, client, baseDN, paging, snapshot))
	} else {
		snapshot.Capabilities = append(snapshot.Capabilities, CapabilityResult{
			Key: "ad_acl", State: "unsupported", LastError: "ACL collection disabled in source config",
		})
	}
	if opts.CollectADCS {
		snapshot.Capabilities = append(snapshot.Capabilities, collectADCS(ctx, client, configDN, paging, snapshot))
	} else {
		snapshot.Capabilities = append(snapshot.Capabilities, CapabilityResult{
			Key: "ad_adcs", State: "unsupported", LastError: "ADCS collection disabled in source config",
		})
	}
	if opts.CollectOUGPO {
		snapshot.Capabilities = append(snapshot.Capabilities, collectADOUGPO(ctx, client, baseDN, paging, snapshot))
	} else {
		snapshot.Capabilities = append(snapshot.Capabilities, CapabilityResult{
			Key: "ad_ou_gpo", State: "unsupported", LastError: "OU/GPO collection disabled in source config",
		})
	}

	directoryDetail := map[string]any{
		"domain":    domainFQDN,
		"full":      snapshot.Full,
		"complete":  snapshot.Complete,
		"computers": len(snapshot.Computers),
		"users":     len(snapshot.Users),
		"groups":    len(snapshot.Groups),
	}
	directoryState := "ready"
	if len(snapshot.Computers)+len(snapshot.Users)+len(snapshot.Groups) == 0 {
		directoryState = "empty"
	}
	snapshot.Capabilities = append([]CapabilityResult{{
		Key:    "ad_directory",
		State:  directoryState,
		Detail: directoryDetail,
	}}, snapshot.Capabilities...)

	return snapshot, nil
}

func collectADACLs(ctx context.Context, client *ldapClient, baseDN string, paging bool, snapshot *ADSnapshot) CapabilityResult {
	result := CapabilityResult{Key: "ad_acl", State: "ready", Detail: map[string]any{}}
	trusteeIndex := buildADTrusteeIndex(snapshot)
	attrs := []string{
		"nTSecurityDescriptor", "objectGUID", "objectSid", "sAMAccountName", "cn", "name", "objectClass",
	}
	type querySpec struct {
		base   string
		scope  int
		filter []byte
		label  string
	}
	specs := []querySpec{
		{base: baseDN, scope: 0, filter: filterPresent("objectClass"), label: "domain_root"},
		{base: baseDN, scope: 2, filter: filterAnd(filterEqual("adminCount", "1"), filterNot(filterEqual("objectClass", "computer"))), label: "privileged"},
	}
	seen := map[string]bool{}
	count := 0
	errorsSeen := []string{}
	for _, spec := range specs {
		entries, err := client.search(ctx, spec.base, spec.scope, spec.filter, attrs, spec.scope > 0, paging && spec.scope > 0)
		if err != nil {
			errorsSeen = append(errorsSeen, spec.label+": "+truncatePlain(err.Error(), 300))
			continue
		}
		for _, entry := range entries {
			raw := entry.first("nTSecurityDescriptor")
			if raw == "" {
				continue
			}
			aces, err := parseWindowsSecurityDescriptor([]byte(raw))
			if err != nil {
				if len(errorsSeen) < 4 {
					errorsSeen = append(errorsSeen, entry.DN+": "+truncatePlain(err.Error(), 180))
				}
				continue
			}
			objectName := firstNonEmpty(entry.first("cn"), entry.first("name"), entry.first("sAMAccountName"), entry.DN)
			objectClass := entry.first("objectClass")
			if classes := entry.all("objectClass"); len(classes) > 0 {
				objectClass = classes[len(classes)-1]
			}
			objectGUID := parseObjectGUID(entry.first("objectGUID"))
			for _, ace := range aces {
				key := entry.DN + "|" + ace.TrusteeSID + "|" + ace.AccessType + "|" + fmt.Sprintf("%d", ace.AccessMask) + "|" + fmt.Sprintf("%t", ace.Inherited)
				if seen[key] {
					continue
				}
				seen[key] = true
				trusteeName := wellKnownSIDName(ace.TrusteeSID)
				trusteeDN := ""
				if trustee, ok := trusteeIndex[strings.ToUpper(strings.TrimSpace(ace.TrusteeSID))]; ok {
					if trusteeName == "" {
						trusteeName = trustee.Name
					}
					trusteeDN = trustee.DN
				}
				snapshot.ACLs = append(snapshot.ACLs, ADACLEntry{
					ObjectGUID:  objectGUID,
					ObjectDN:    entry.DN,
					ObjectName:  objectName,
					ObjectClass: objectClass,
					TrusteeSID:  ace.TrusteeSID,
					TrusteeDN:   trusteeDN,
					TrusteeName: trusteeName,
					AccessType:  ace.AccessType,
					AccessMask:  ace.AccessMask,
					Rights:      ace.Rights,
					Inherited:   ace.Inherited,
					Inheritance: ace.Inheritance,
				})
				count++
				if count >= 50000 {
					break
				}
			}
			if count >= 50000 {
				break
			}
		}
		if count >= 50000 {
			break
		}
	}
	result.Detail["entries"] = len(snapshot.ACLs)
	if len(errorsSeen) > 0 {
		result.Detail["warnings"] = errorsSeen
	}
	if len(snapshot.ACLs) == 0 {
		if len(errorsSeen) > 0 {
			result.State = "error"
			result.LastError = errorsSeen[0]
		} else {
			result.State = "empty"
		}
	}
	return result
}

type adTrusteeInfo struct {
	Name string
	DN   string
}

// buildADTrusteeIndex resolves SIDs in the current directory snapshot to a
// display name and distinguished name. ACL collection only receives the
// security descriptor SID, so this keeps ACL rows readable and linkable
// without a second LDAP lookup per ACE.
func buildADTrusteeIndex(snapshot *ADSnapshot) map[string]adTrusteeInfo {
	out := map[string]adTrusteeInfo{}
	if snapshot == nil {
		return out
	}
	add := func(sid, name, dn string) {
		sid = strings.ToUpper(strings.TrimSpace(sid))
		if sid == "" {
			return
		}
		existing := out[sid]
		if existing.Name == "" {
			existing.Name = strings.TrimSpace(name)
		}
		if existing.DN == "" {
			existing.DN = strings.TrimSpace(dn)
		}
		out[sid] = existing
	}
	for _, user := range snapshot.Users {
		add(user.ObjectSID, firstNonEmpty(user.DisplayName, user.SAMAccountName, user.UPN), extraString(user.Extra, "distinguished_name"))
	}
	for _, group := range snapshot.Groups {
		add(group.ObjectSID, firstNonEmpty(group.DisplayName, group.SAMAccountName), extraString(group.Extra, "distinguished_name"))
	}
	for _, computer := range snapshot.Computers {
		add(computer.ObjectSID, firstNonEmpty(computer.Hostname, computer.FQDN, computer.SAMAccountName), extraString(computer.Extra, "distinguished_name"))
	}
	return out
}

func extraString(extra map[string]any, key string) string {
	if extra == nil {
		return ""
	}
	value, _ := extra[key].(string)
	return strings.TrimSpace(value)
}

func collectADCS(ctx context.Context, client *ldapClient, configDN string, paging bool, snapshot *ADSnapshot) CapabilityResult {
	result := CapabilityResult{Key: "ad_adcs", State: "ready", Detail: map[string]any{}}
	if strings.TrimSpace(configDN) == "" {
		result.State = "error"
		result.LastError = "configurationNamingContext unavailable; cannot read ADCS configuration"
		return result
	}
	pkiBase := "CN=Public Key Services,CN=Services," + configDN
	caEntries, caErr := client.search(ctx, pkiBase, 2, filterEqual("objectClass", "pKIEnrollmentService"), []string{
		"name", "displayName", "dNSHostName", "certificateTemplates", "flags", "whenChanged",
	}, true, paging)
	templateEntries, tplErr := client.search(ctx, pkiBase, 2, filterEqual("objectClass", "pKICertificateTemplate"), []string{
		"name", "displayName", "msPKI-Template-Schema-Version", "msPKI-Enrollment-Flag",
		"msPKI-Certificate-Name-Flag", "msPKI-RA-Signature", "pKIExtendedKeyUsage",
		"msPKI-Certificate-Application-Policy", "revision", "flags", "whenChanged",
	}, true, paging)
	errorsSeen := []string{}
	if caErr != nil {
		errorsSeen = append(errorsSeen, "authorities: "+truncatePlain(caErr.Error(), 240))
	}
	if tplErr != nil {
		errorsSeen = append(errorsSeen, "templates: "+truncatePlain(tplErr.Error(), 240))
	}
	seenCA := map[string]bool{}
	for _, entry := range caEntries {
		name := firstNonEmpty(entry.first("name"), entry.first("displayName"), entry.DN)
		key := strings.ToLower(strings.TrimSpace(firstNonEmpty(entry.first("dNSHostName"), name)))
		if key == "" || seenCA[key] {
			continue
		}
		seenCA[key] = true
		snapshot.ADCSAuthorities = append(snapshot.ADCSAuthorities, ADCSAuthority{
			Key:                  key,
			Name:                 name,
			DisplayName:          strings.TrimSpace(entry.first("displayName")),
			DNSHostName:          strings.ToLower(strings.TrimSpace(entry.first("dNSHostName"))),
			CertificateTemplates: cleanStrings(entry.all("certificateTemplates"), 256, 256),
			Flags:                parseLDAPInt(entry.first("flags")),
			Extra: map[string]any{
				"distinguished_name": entry.DN,
				"when_changed":       entry.first("whenChanged"),
			},
		})
	}
	seenTpl := map[string]bool{}
	for _, entry := range templateEntries {
		name := firstNonEmpty(entry.first("name"), entry.first("displayName"), entry.DN)
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" || seenTpl[key] {
			continue
		}
		seenTpl[key] = true
		nameFlags := parseLDAPInt(entry.first("msPKI-Certificate-Name-Flag"))
		enrollmentFlags := parseLDAPInt(entry.first("msPKI-Enrollment-Flag"))
		raSignature := parseLDAPInt(entry.first("msPKI-RA-Signature"))
		ekus := cleanStrings(append(entry.all("pKIExtendedKeyUsage"), entry.all("msPKI-Certificate-Application-Policy")...), 64, 128)
		indicators := adcsTemplateIndicators(nameFlags, enrollmentFlags, raSignature, ekus)
		snapshot.ADCSTemplates = append(snapshot.ADCSTemplates, ADCSTemplate{
			Key:              key,
			Name:             name,
			DisplayName:      strings.TrimSpace(entry.first("displayName")),
			SchemaVersion:    parseLDAPInt(entry.first("msPKI-Template-Schema-Version")),
			EnrollmentFlags:  enrollmentFlags,
			NameFlags:        nameFlags,
			RASignature:      raSignature,
			ExtendedKeyUsage: ekus,
			Indicators:       indicators,
			Extra: map[string]any{
				"distinguished_name": entry.DN,
				"revision":           entry.first("revision"),
				"flags":              entry.first("flags"),
				"when_changed":       entry.first("whenChanged"),
			},
		})
	}
	result.Detail["authorities"] = len(snapshot.ADCSAuthorities)
	result.Detail["templates"] = len(snapshot.ADCSTemplates)
	if len(errorsSeen) > 0 {
		result.Detail["warnings"] = errorsSeen
	}
	if len(snapshot.ADCSAuthorities)+len(snapshot.ADCSTemplates) == 0 {
		if len(errorsSeen) > 0 {
			result.State = "error"
			result.LastError = errorsSeen[0]
		} else {
			result.State = "empty"
		}
	}
	return result
}

func adcsTemplateIndicators(nameFlags, enrollmentFlags, raSignature int64, ekus []string) []string {
	indicators := make([]string, 0, 8)
	if nameFlags&0x1 != 0 {
		indicators = append(indicators, "enrollee_supplies_subject")
	}
	if nameFlags&0x10000 != 0 {
		indicators = append(indicators, "enrollee_supplies_alt_name")
	}
	if enrollmentFlags&0x2 == 0 {
		indicators = append(indicators, "no_manager_approval")
	}
	if raSignature == 0 {
		indicators = append(indicators, "no_ra_signature_required")
	}
	if enrollmentFlags&0x20 != 0 {
		indicators = append(indicators, "auto_enrollment")
	}
	for _, eku := range ekus {
		switch strings.TrimSpace(eku) {
		case "2.5.29.37.0":
			indicators = append(indicators, "any_purpose_eku")
		case "1.3.6.1.5.5.7.3.2":
			indicators = append(indicators, "client_auth_eku")
		case "1.3.6.1.4.1.311.20.2.2":
			indicators = append(indicators, "smartcard_logon_eku")
		case "1.3.6.1.4.1.311.20.2.1":
			indicators = append(indicators, "enrollment_agent_eku")
		}
	}
	return mergeUnique(nil, indicators...)
}

func collectADOUGPO(ctx context.Context, client *ldapClient, baseDN string, paging bool, snapshot *ADSnapshot) CapabilityResult {
	result := CapabilityResult{Key: "ad_ou_gpo", State: "ready", Detail: map[string]any{}}
	ouEntries, ouErr := client.search(ctx, baseDN, 2, filterEqual("objectClass", "organizationalUnit"), []string{
		"name", "gPLink", "gPOptions", "whenChanged",
	}, false, paging)
	gpoBase := "CN=Policies,CN=System," + baseDN
	gpoEntries, gpoErr := client.search(ctx, gpoBase, 2, filterEqual("objectClass", "groupPolicyContainer"), []string{
		"cn", "displayName", "gPCFileSysPath", "flags", "versionNumber", "whenChanged",
	}, true, paging)
	errorsSeen := []string{}
	if ouErr != nil {
		errorsSeen = append(errorsSeen, "ous: "+truncatePlain(ouErr.Error(), 240))
	}
	if gpoErr != nil {
		errorsSeen = append(errorsSeen, "gpos: "+truncatePlain(gpoErr.Error(), 240))
	}
	seenOU := map[string]bool{}
	for _, entry := range ouEntries {
		key := strings.ToLower(strings.TrimSpace(entry.DN))
		if key == "" || seenOU[key] {
			continue
		}
		seenOU[key] = true
		links := parseGPLinks(entry.first("gPLink"))
		snapshot.OUs = append(snapshot.OUs, ADOU{
			Key:          key,
			Name:         firstNonEmpty(entry.first("name"), entry.DN),
			DN:           entry.DN,
			LinkedGPODNs: links,
			GPOOptions:   parseLDAPInt(entry.first("gPOptions")),
			Extra:        map[string]any{"when_changed": entry.first("whenChanged")},
		})
	}
	seenGPO := map[string]bool{}
	for _, entry := range gpoEntries {
		key := strings.ToLower(strings.TrimSpace(firstNonEmpty(entry.first("cn"), entry.DN)))
		if key == "" || seenGPO[key] {
			continue
		}
		seenGPO[key] = true
		snapshot.GPOs = append(snapshot.GPOs, ADGPO{
			Key:         key,
			DisplayName: strings.TrimSpace(entry.first("displayName")),
			DN:          entry.DN,
			SYSVolPath:  strings.TrimSpace(entry.first("gPCFileSysPath")),
			Flags:       parseLDAPInt(entry.first("flags")),
			Version:     parseLDAPInt(entry.first("versionNumber")),
			Extra:       map[string]any{"when_changed": entry.first("whenChanged")},
		})
	}
	result.Detail["ous"] = len(snapshot.OUs)
	result.Detail["gpos"] = len(snapshot.GPOs)
	if len(errorsSeen) > 0 {
		result.Detail["warnings"] = errorsSeen
	}
	if len(snapshot.OUs)+len(snapshot.GPOs) == 0 {
		if len(errorsSeen) > 0 {
			result.State = "error"
			result.LastError = errorsSeen[0]
		} else {
			result.State = "empty"
		}
	}
	return result
}

func parseGPLinks(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	out := make([]string, 0, 4)
	for len(raw) > 0 {
		start := strings.IndexByte(raw, '[')
		if start < 0 {
			break
		}
		end := strings.IndexByte(raw[start+1:], ']')
		if end < 0 {
			break
		}
		link := raw[start+1 : start+1+end]
		raw = raw[start+1+end+1:]
		if idx := strings.IndexByte(link, ';'); idx >= 0 {
			link = link[:idx]
		}
		link = strings.TrimSpace(link)
		if len(link) >= 7 && strings.EqualFold(link[:7], "LDAP://") {
			link = link[7:]
		}
		if link != "" {
			out = appendUnique(out, link)
		}
	}
	return out
}

func domainNetBIOS(ctx context.Context, client *ldapClient, configDN, baseDN string, paging bool) string {
	if configDN == "" {
		return ""
	}
	base := "CN=Partitions," + configDN
	entries, err := client.search(ctx, base, 2, filterEqual("nCName", baseDN), []string{
		"nETBIOSName", "dnsRoot", "nCName",
	}, true, paging)
	if err != nil || len(entries) == 0 {
		return ""
	}
	return strings.TrimSpace(entries[0].first("nETBIOSName"))
}

func trustDirection(raw string) string {
	switch parseLDAPInt(raw) {
	case 1:
		return "inbound"
	case 2:
		return "outbound"
	case 3:
		return "bidirectional"
	default:
		return "unknown"
	}
}

func trustType(raw string) string {
	switch parseLDAPInt(raw) {
	case 1:
		return "downlevel"
	case 2:
		return "uplevel"
	case 3:
		return "mit"
	case 4:
		return "dce"
	default:
		return "unknown"
	}
}

func isPrivilegedGroupRID(rid uint32) bool {
	switch rid {
	case 512, 518, 519, 544, 548, 549, 550, 551, 552, 553, 554, 555, 556, 557:
		return true
	}
	return false
}

func appendUnique(list []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return list
	}
	for _, existing := range list {
		if strings.EqualFold(existing, value) {
			return list
		}
	}
	return append(list, value)
}

func cleanStrings(values []string, maxItems, maxLen int) []string {
	if maxItems <= 0 {
		maxItems = 64
	}
	if maxLen <= 0 {
		maxLen = 256
	}
	out := make([]string, 0, len(values))
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if len(value) > maxLen {
			value = value[:maxLen]
		}
		out = appendUnique(out, value)
		if len(out) >= maxItems {
			break
		}
	}
	return out
}

func stringValue(v any) string {
	if v == nil {
		return ""
	}
	switch value := v.(type) {
	case string:
		return value
	case jsonNumber:
		return string(value)
	default:
		return fmt.Sprint(v)
	}
}

type jsonNumber string

func boolValue(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case string:
		return strings.EqualFold(strings.TrimSpace(value), "true")
	default:
		return false
	}
}

func intValue(v any, fallback int) int {
	if v == nil {
		return fallback
	}
	switch value := v.(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err == nil {
			return n
		}
	}
	return fallback
}
