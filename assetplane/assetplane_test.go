package assetplane

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestBERRoundTripAndBounds(t *testing.T) {
	if got := berLength(127); !bytes.Equal(got, []byte{0x7f}) {
		t.Fatalf("short length = %x", got)
	}
	if got := berLength(128); !bytes.Equal(got, []byte{0x81, 0x80}) {
		t.Fatalf("long length = %x", got)
	}
	if got := berLength(300); !bytes.Equal(got, []byte{0x82, 0x01, 0x2c}) {
		t.Fatalf("two-byte length = %x", got)
	}
	if got := berInt(128); !bytes.Equal(got, []byte{0x02, 0x02, 0x00, 0x80}) {
		t.Fatalf("positive int encoding = %x", got)
	}
	encoded := berSeq(berInt(7), berOctet("hello"))
	tag, value, err := readBER(bufio.NewReader(bytes.NewReader(encoded)))
	if err != nil || tag != berTagSequence {
		t.Fatalf("readBER tag=%x err=%v", tag, err)
	}
	tag, intValue, rest, err := berNext(value)
	if err != nil || tag != berTagInteger {
		t.Fatalf("berNext int tag=%x err=%v", tag, err)
	}
	if got, err := berDecodeInt(tag, intValue); err != nil || got != 7 {
		t.Fatalf("berDecodeInt=%d err=%v", got, err)
	}
	tag, text, rest, err := berNext(rest)
	if err != nil || tag != berTagOctetString || string(text) != "hello" || len(rest) != 0 {
		t.Fatalf("berNext text tag=%x text=%q rest=%d err=%v", tag, text, len(rest), err)
	}
	if tag, value, rest, err := berNext([]byte{0x04, 0x82, 0x01}); err == nil || tag != 0 || value != nil || rest != nil {
		t.Fatalf("truncated long length should fail: %x %x %x %v", tag, value, rest, err)
	}
	if _, _, err := readBER(bufio.NewReader(bytes.NewReader([]byte{0x30, 0x85, 0, 0, 0, 0, 0}))); err == nil {
		t.Fatal("unsupported BER length should fail")
	}
	if got := berDecodeBool([]byte{0xff}); !got {
		t.Fatal("BER boolean 0xff should be true")
	}
	if got := berDecodeBool([]byte{0}); got {
		t.Fatal("BER boolean 0 should be false")
	}
}

func TestLDAPOptionsValidationAndEncoding(t *testing.T) {
	base := SourceRuntime{
		Config: map[string]any{
			"url":                "ldap://dc.lab.test",
			"base_dn":            "DC=lab,DC=test",
			"start_tls":          true,
			"timeout_seconds":    10,
			"max_entries":        500,
			"collect_trusts":     true,
			"collect_delegation": true,
		},
		Credentials: map[string]string{"bind_dn": "CN=svc,DC=lab,DC=test", "password": "super-secret-value"},
	}
	opts, err := ParseLDAPOptions(base)
	if err != nil {
		t.Fatalf("ParseLDAPOptions: %v", err)
	}
	if opts.URL != "ldap://dc.lab.test:389" || opts.MaxEntries != 500 || opts.Timeout != 10*time.Second {
		t.Fatalf("unexpected options: %+v", opts)
	}
	base.Config["start_tls"] = false
	if _, err := ParseLDAPOptions(base); err == nil {
		t.Fatal("plain LDAP without StartTLS must be rejected")
	}
	base.Config["start_tls"] = true
	base.Config["url"] = "ldaps://dc.lab.test:1636"
	opts, err = ParseLDAPOptions(base)
	if err != nil || opts.URL != "ldaps://dc.lab.test:1636" {
		t.Fatalf("ldaps options=%+v err=%v", opts, err)
	}
	delete(base.Credentials, "password")
	if _, err := ParseLDAPOptions(base); err == nil {
		t.Fatal("missing password must be rejected")
	}
}

func TestLDAPFilterAndEntryParsing(t *testing.T) {
	if got := ldapEscapeFilter(`a*(b)\c`); got != `a\2a\28b\29\5cc` {
		t.Fatalf("escaped filter = %q", got)
	}
	filter := filterAnd(filterPresent("objectClass"), filterEqual("sAMAccountName", "a*b"))
	if len(filter) == 0 || filter[0] != 0xa0 {
		t.Fatalf("filterAnd = %x", filter)
	}
	entryValue := berConcat(
		berOctet("CN=alice,DC=lab,DC=test"),
		berSeq(
			berSeq(berOctet("sAMAccountName"), berSet(berOctet("alice"))),
			berSeq(berOctet("memberOf"), berSet(berOctet("CN=g1,DC=lab,DC=test"), berOctet("CN=g2,DC=lab,DC=test"))),
		),
	)
	entry, err := parseSearchEntry(entryValue)
	if err != nil {
		t.Fatalf("parseSearchEntry: %v", err)
	}
	if entry.DN != "CN=alice,DC=lab,DC=test" || entry.first("samaccountname") != "alice" {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	if got := entry.all("memberof"); len(got) != 2 || got[1] != "CN=g2,DC=lab,DC=test" {
		t.Fatalf("memberOf = %#v", got)
	}
	if _, err := parseSearchEntry([]byte{0x04, 0x01, 'x'}); err == nil {
		t.Fatal("missing attribute sequence should fail")
	}
}

func TestLDAPObjectGUIDPagingAndSID(t *testing.T) {
	guid := parseObjectGUID(string([]byte{
		0x78, 0x56, 0x34, 0x12, 0xbc, 0x9a, 0xde, 0xf0,
		0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08,
	}))
	if guid != "12345678-9abc-f0de-0102-030405060708" {
		t.Fatalf("guid = %q", guid)
	}
	if got := parseObjectGUID("plain"); got != "plain" {
		t.Fatalf("non-guid fallback = %q", got)
	}
	sidRaw := []byte{1, 2, 0, 0, 0, 0, 0, 5, 21, 0, 0, 0, 0xe8, 3, 0, 0}
	if got := parseSID(string(sidRaw)); got != "S-1-5-21-1000" {
		t.Fatalf("sid = %q", got)
	}
	if got := sidRID("S-1-5-21-1000"); got != 1000 {
		t.Fatalf("rid = %d", got)
	}
	ctrl := pagedControl([]byte("next-page"), 250)
	encoded := encodeLDAPControls([]ldapControl{ctrl})
	tag, value, _, err := berNext(encoded)
	if err != nil || tag != 0xa0 {
		t.Fatalf("controls frame tag=%x err=%v", tag, err)
	}
	controls, err := parseLDAPControls(value)
	if err != nil || len(controls) != 1 || controls[0].OID != ldapPagedResultsOID {
		t.Fatalf("controls = %+v err=%v", controls, err)
	}
	if got := parsePagedCookie(&ldapMessage{Controls: controls}); string(got) != "next-page" {
		t.Fatalf("paged cookie = %q", got)
	}
}

func TestParseEntraOptionsAndClientAssertion(t *testing.T) {
	src := SourceRuntime{
		Config: map[string]any{
			"tenant_id":                  "tenant-1",
			"client_id":                  "client-1",
			"cloud_environment":          "usgov",
			"timeout_seconds":            30,
			"collect_pim":                false,
			"collect_conditional_access": false,
			"collect_azure_rbac":         false,
			"collect_intune":             false,
		},
		Credentials: map[string]string{"client_secret": "secret-1"},
	}
	opts, err := ParseEntraOptions(src)
	if err != nil {
		t.Fatalf("ParseEntraOptions: %v", err)
	}
	if opts.CloudEnv != "usgovernment" || !strings.Contains(opts.TokenURL, "login.microsoftonline.us") ||
		!strings.Contains(opts.GraphBaseURL, "graph.microsoft.us") || opts.CollectPIM ||
		opts.CollectCA || opts.CollectRBAC || opts.CollectIntune {
		t.Fatalf("unexpected options: %+v", opts)
	}
	src.Config["cloud_environment"] = "mooncake"
	opts, err = ParseEntraOptions(src)
	if err != nil || opts.CloudEnv != "china" || !strings.Contains(opts.GraphBaseURL, "chinacloudapi.cn") {
		t.Fatalf("china options=%+v err=%v", opts, err)
	}
	src.Config["cloud_environment"] = "invalid"
	if _, err := ParseEntraOptions(src); err == nil {
		t.Fatal("unsupported cloud environment must be rejected")
	}
	src.Credentials = nil
	if _, err := ParseEntraOptions(src); err == nil {
		t.Fatal("missing credentials must be rejected")
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "suncrow-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	assertionOpts := EntraOptions{ClientID: "client-1", ClientCertPEM: string(certPEM), ClientKeyPEM: string(keyPEM)}
	assertion, err := clientAssertion(assertionOpts, "https://login.example/token")
	if err != nil {
		t.Fatalf("clientAssertion: %v", err)
	}
	if len(strings.Split(assertion, ".")) != 3 {
		t.Fatalf("assertion is not a JWT: %q", assertion)
	}
	assertionOpts.ClientKeyPEM = "not-pem"
	if _, err := clientAssertion(assertionOpts, "https://login.example/token"); err == nil {
		t.Fatal("invalid private key must fail")
	}
}

func TestCollectEntraTracksFullResourcesPerResource(t *testing.T) {
	var serverURL string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON := func(value any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(value)
		}
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			if r.Form.Get("client_id") != "client-1" || r.Form.Get("client_secret") != "secret-1" {
				http.Error(w, "bad client", http.StatusUnauthorized)
				return
			}
			writeJSON(map[string]any{"access_token": "token-1", "expires_in": 3600})
		case "/v1.0/organization":
			writeJSON(map[string]any{
				"id": "tenant-1", "displayName": "Tenant One",
				"verifiedDomains": []map[string]any{{"name": "one.example"}},
			})
		case "/v1.0/users/delta":
			if strings.Contains(r.URL.RawQuery, "expired") {
				w.WriteHeader(http.StatusBadRequest)
				writeJSON(map[string]any{"error": map[string]any{"code": "InvalidDeltaToken", "message": "expired"}})
				return
			}
			writeJSON(map[string]any{
				"value":            []map[string]any{{"id": "user-1", "userPrincipalName": "alice@one.example", "displayName": "Alice"}},
				"@odata.deltaLink": serverURL + "/v1.0/users/delta?deltatoken=new-users",
			})
		case "/v1.0/groups/delta":
			writeJSON(map[string]any{
				"value":            []map[string]any{{"id": "group-1", "displayName": "Operators"}},
				"@odata.deltaLink": serverURL + "/v1.0/groups/delta?deltatoken=new-groups",
			})
		case "/v1.0/groups":
			writeJSON(map[string]any{"value": []map[string]any{{
				"id": "group-1", "members": []map[string]any{{"id": "user-1"}},
			}}})
		case "/v1.0/servicePrincipals/delta":
			writeJSON(map[string]any{
				"value":            []map[string]any{},
				"@odata.deltaLink": serverURL + "/v1.0/servicePrincipals/delta?deltatoken=new-sp",
			})
		case "/v1.0/applications/delta":
			writeJSON(map[string]any{
				"value":            []map[string]any{},
				"@odata.deltaLink": serverURL + "/v1.0/applications/delta?deltatoken=new-apps",
			})
		case "/v1.0/devices/delta":
			writeJSON(map[string]any{
				"value":            []map[string]any{},
				"@odata.deltaLink": serverURL + "/v1.0/devices/delta?deltatoken=new-devices",
			})
		case "/v1.0/directoryRoles":
			http.Error(w, "forbidden", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	serverURL = server.URL

	src := SourceRuntime{
		Config: map[string]any{
			"tenant_id":                  "tenant-1",
			"client_id":                  "client-1",
			"token_url":                  server.URL + "/token",
			"graph_base_url":             server.URL + "/v1.0",
			"graph_resource":             server.URL,
			"collect_pim":                false,
			"collect_conditional_access": false,
			"collect_azure_rbac":         false,
			"collect_intune":             false,
		},
		Credentials: map[string]string{"client_secret": "secret-1"},
		Cursor: map[string]any{
			"users":             server.URL + "/v1.0/users/delta?deltatoken=expired",
			"groups":            server.URL + "/v1.0/groups/delta?deltatoken=previous",
			"servicePrincipals": server.URL + "/v1.0/servicePrincipals/delta?deltatoken=previous",
			"applications":      server.URL + "/v1.0/applications/delta?deltatoken=previous",
			"devices":           server.URL + "/v1.0/devices/delta?deltatoken=previous",
		},
	}
	snap, err := CollectEntra(context.Background(), src, false)
	if err != nil {
		t.Fatalf("CollectEntra: %v", err)
	}
	if !snap.FullResources["users"] {
		t.Fatal("users delta fallback must be marked full")
	}
	for _, resource := range []string{"groups", "servicePrincipals", "applications", "devices"} {
		if snap.FullResources[resource] {
			t.Fatalf("%s should remain incremental: %#v", resource, snap.FullResources)
		}
	}
	if snap.Full {
		t.Fatal("a partial resource fallback must not mark the whole snapshot full")
	}
	if len(snap.Identities) != 2 || len(snap.Identities[0].Groups) != 1 {
		t.Fatalf("identities = %+v", snap.Identities)
	}
	if snap.Cursor["users"] != server.URL+"/v1.0/users/delta?deltatoken=new-users" {
		t.Fatalf("users cursor = %#v", snap.Cursor["users"])
	}
	if snap.Cursor["groups"] != server.URL+"/v1.0/groups/delta?deltatoken=new-groups" {
		t.Fatalf("groups cursor = %#v", snap.Cursor["groups"])
	}
	var directoryState string
	for _, capability := range snap.Capabilities {
		if capability.Key == "entra_directory" {
			directoryState = capability.State
		}
	}
	if directoryState != "ready" {
		t.Fatalf("directory capability state = %q", directoryState)
	}
}

func TestDeltaCollectionFallsBackToPlainCollection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"token","expires_in":3600}`)
		case "/users/delta":
			http.Error(w, "delta unsupported", http.StatusBadRequest)
		case "/users":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"value":[{"id":"u1"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	opts := EntraOptions{ClientID: "client-1", ClientSecret: "secret-1", TokenURL: server.URL + "/token", Timeout: 5 * time.Second}
	oauth := newOAuthClient(opts)
	graph := &graphClient{http: oauth.http, oauth: oauth, baseURL: server.URL, resource: server.URL}
	items, deleted, delta, usedFull, err := graph.deltaCollection(context.Background(), "users", "/users/delta", "", true)
	if err != nil {
		t.Fatalf("deltaCollection fallback: %v", err)
	}
	if !usedFull || len(items) != 1 || len(deleted) != 0 || delta != "" {
		t.Fatalf("items=%d deleted=%d delta=%q full=%v", len(items), len(deleted), delta, usedFull)
	}
}

func TestRedactSecrets(t *testing.T) {
	credentials := map[string]string{
		"client_secret": "s3cr3t-value",
		"password":      "P@ssword123",
	}
	message := "client_secret=s3cr3t-value Authorization: Bearer eyJabc.def.ghi password=P%40ssword123 " +
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----"
	out := RedactSecrets(message, credentials)
	for _, forbidden := range []string{"s3cr3t-value", "eyJabc.def.ghi", "P%40ssword123", "MIIEowIBAAKCAQEA", "P@ssword123"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("redaction leaked %q in %q", forbidden, out)
		}
	}
	if !strings.Contains(out, "[redacted private key]") || !strings.Contains(out, "Bearer [redacted]") {
		t.Fatalf("redaction output = %q", out)
	}
}

func TestADCSTemplateIndicatorsAutoEnrollmentBit(t *testing.T) {
	set := adcsTemplateIndicators(0, 0x20, 0, nil)
	if !containsString(set, "auto_enrollment") {
		t.Fatalf("CT_FLAG_AUTO_ENROLLMENT (0x20) must mark auto_enrollment: %v", set)
	}
	previousApproval := adcsTemplateIndicators(0, 0x40, 0, nil)
	if containsString(previousApproval, "auto_enrollment") {
		t.Fatalf("CT_FLAG_PREVIOUS_APPROVAL_VALIDATE_REENROLLMENT (0x40) must not mark auto_enrollment: %v", previousApproval)
	}
	if !containsString(adcsTemplateIndicators(0x1, 0x2, 1, []string{"2.5.29.37.0"}), "any_purpose_eku") {
		t.Fatal("EKU and template indicators must remain intact")
	}
}

func TestBuildADTrusteeIndexResolvesUsersGroupsAndComputers(t *testing.T) {
	snap := &ADSnapshot{
		Users: []ADUser{
			{
				ObjectSID:      "s-1-5-21-1-2-3-1001",
				DisplayName:    "Alice Admin",
				SAMAccountName: "alice",
				Extra:          map[string]any{"distinguished_name": "CN=Alice Admin,OU=Ops,DC=lab,DC=test"},
			},
			{
				ObjectSID:      "S-1-5-21-1-2-3-1002",
				SAMAccountName: "bob",
				Extra:          map[string]any{"distinguished_name": "CN=Bob,OU=Ops,DC=lab,DC=test"},
			},
		},
		Groups: []ADGroup{{
			ObjectSID:   "S-1-5-21-1-2-3-512",
			DisplayName: "Domain Admins",
			Extra:       map[string]any{"distinguished_name": "CN=Domain Admins,CN=Users,DC=lab,DC=test"},
		}},
		Computers: []ADComputer{{
			ObjectSID: "S-1-5-21-1-2-3-2001",
			Hostname:  "DC01",
			Extra:     map[string]any{"distinguished_name": "CN=DC01,OU=Domain Controllers,DC=lab,DC=test"},
		}},
	}
	idx := buildADTrusteeIndex(snap)
	if got := idx["S-1-5-21-1-2-3-1001"]; got.Name != "Alice Admin" || got.DN != "CN=Alice Admin,OU=Ops,DC=lab,DC=test" {
		t.Fatalf("user trustee = %+v", got)
	}
	if got := idx["S-1-5-21-1-2-3-1002"]; got.Name != "bob" || got.DN != "CN=Bob,OU=Ops,DC=lab,DC=test" {
		t.Fatalf("fallback user trustee = %+v", got)
	}
	if got := idx["S-1-5-21-1-2-3-512"]; got.Name != "Domain Admins" {
		t.Fatalf("group trustee = %+v", got)
	}
	if got := idx["S-1-5-21-1-2-3-2001"]; got.Name != "DC01" {
		t.Fatalf("computer trustee = %+v", got)
	}
}

func TestParseGPLinksDeduplicatesAndStripsFlags(t *testing.T) {
	raw := "[LDAP://CN=G1,CN=Policies,CN=System,DC=lab,DC=test;0]" +
		"[LDAP://CN=G2,CN=Policies,CN=System,DC=lab,DC=test;2]" +
		"[LDAP://CN=G1,CN=Policies,CN=System,DC=lab,DC=test;0]"
	got := parseGPLinks(raw)
	if len(got) != 2 || got[0] != "CN=G1,CN=Policies,CN=System,DC=lab,DC=test" ||
		got[1] != "CN=G2,CN=Policies,CN=System,DC=lab,DC=test" {
		t.Fatalf("unexpected GPLinks: %#v", got)
	}
}

func testWindowsSID(authority uint64, subs ...uint32) []byte {
	out := make([]byte, 8+len(subs)*4)
	out[0] = 1
	out[1] = byte(len(subs))
	for i := 0; i < 6; i++ {
		out[2+i] = byte(authority >> uint(8*(5-i)))
	}
	for i, sub := range subs {
		binary.LittleEndian.PutUint32(out[8+i*4:], sub)
	}
	return out
}

func testWindowsACE(aceType, flags byte, mask uint32, sid []byte, objectFlags uint32, objectACE bool) []byte {
	bodyLen := 4 + len(sid)
	if objectACE {
		bodyLen += 4
	}
	ace := make([]byte, 4+bodyLen)
	ace[0] = aceType
	ace[1] = flags
	binary.LittleEndian.PutUint16(ace[2:4], uint16(len(ace)))
	binary.LittleEndian.PutUint32(ace[4:8], mask)
	offset := 8
	if objectACE {
		binary.LittleEndian.PutUint32(ace[8:12], objectFlags)
		offset = 12
	}
	copy(ace[offset:], sid)
	return ace
}

func TestParseWindowsSecurityDescriptorACEs(t *testing.T) {
	aces := [][]byte{
		testWindowsACE(0x00, 0x10, 0x10000000, testWindowsSID(5, 21, 1000, 512), 0, false),
		testWindowsACE(0x01, 0x00, 0x00040000, testWindowsSID(5, 21, 1000, 1001), 0, false),
		testWindowsACE(0x05, 0x02, 0x00000020, testWindowsSID(5, 32, 544), 0, true),
	}
	aclSize := 8
	for _, ace := range aces {
		aclSize += len(ace)
	}
	dacl := make([]byte, aclSize)
	dacl[0] = 2
	binary.LittleEndian.PutUint16(dacl[2:4], uint16(aclSize))
	binary.LittleEndian.PutUint16(dacl[4:6], uint16(len(aces)))
	offset := 8
	for _, ace := range aces {
		copy(dacl[offset:], ace)
		offset += len(ace)
	}
	raw := make([]byte, 20+len(dacl))
	raw[0] = 1
	binary.LittleEndian.PutUint16(raw[2:4], seDACLPresent)
	binary.LittleEndian.PutUint32(raw[16:20], 20)
	copy(raw[20:], dacl)

	parsed, err := parseWindowsSecurityDescriptor(raw)
	if err != nil {
		t.Fatalf("parseWindowsSecurityDescriptor: %v", err)
	}
	if len(parsed) != 3 {
		t.Fatalf("ACE count = %d, want 3", len(parsed))
	}
	if parsed[0].AccessType != "allow" || !parsed[0].Inherited || parsed[0].TrusteeSID != "S-1-5-21-1000-512" ||
		!containsString(parsed[0].Rights, "GenericAll") || parsed[0].Inheritance != "inherited" {
		t.Fatalf("allow ACE = %+v", parsed[0])
	}
	if parsed[1].AccessType != "deny" || parsed[1].TrusteeSID != "S-1-5-21-1000-1001" ||
		!containsString(parsed[1].Rights, "WriteDACL") {
		t.Fatalf("deny ACE = %+v", parsed[1])
	}
	if parsed[2].AccessType != "allow" || parsed[2].TrusteeSID != "S-1-5-32-544" ||
		!containsString(parsed[2].Rights, "WriteProperty") || parsed[2].Inheritance != "container_inherit" {
		t.Fatalf("object ACE = %+v", parsed[2])
	}
}

func newTestGraphClient(t *testing.T, handler func(http.ResponseWriter, *http.Request)) *graphClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"token-1","expires_in":3600}`)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	opts := EntraOptions{
		ClientID:     "client-1",
		ClientSecret: "secret-1",
		TokenURL:     server.URL + "/token",
		Timeout:      5 * time.Second,
	}
	oauth := newOAuthClient(opts)
	return &graphClient{http: oauth.http, oauth: oauth, baseURL: server.URL + "/v1.0", resource: server.URL}
}

func TestCollectAppGrantsUsesMinimalFallback(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		name := "batch"
		if fallback {
			name = "fallback"
		}
		t.Run(name, func(t *testing.T) {
			var fallbackCalls int
			graph := newTestGraphClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/v1.0/$batch":
					var body struct {
						Requests []struct {
							ID  string `json:"id"`
							URL string `json:"url"`
						} `json:"requests"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						http.Error(w, err.Error(), http.StatusBadRequest)
						return
					}
					if len(body.Requests) == 0 {
						http.Error(w, "missing requests", http.StatusBadRequest)
						return
					}
					if strings.Contains(body.Requests[0].URL, "appRoleAssignments") {
						if fallback && strings.Contains(body.Requests[0].URL, "resourceDisplayName") {
							_ = json.NewEncoder(w).Encode(map[string]any{
								"responses": []map[string]any{{
									"id": "1", "status": http.StatusBadRequest,
									"body": map[string]any{"error": map[string]any{"code": "BadRequest", "message": "invalid select"}},
								}},
							})
							return
						}
						_ = json.NewEncoder(w).Encode(map[string]any{
							"responses": []map[string]any{{
								"id": "1", "status": http.StatusOK,
								"body": map[string]any{"value": []map[string]any{{
									"id": "grant-1", "appRoleId": "role-1", "principalId": "user-1",
									"principalType": "User", "resourceDisplayName": "Microsoft Graph", "resourceId": "res-1",
								}}},
							}},
						})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"responses": []map[string]any{{
							"id": "1", "status": http.StatusOK,
							"body": map[string]any{"appRoles": []map[string]any{{
								"id": "role-1", "displayName": "User.Read.All", "value": "User.Read.All",
							}}},
						}},
					})
				case r.URL.Path == "/v1.0/servicePrincipals/sp-1/appRoleAssignments":
					fallbackCalls++
					if strings.Contains(r.URL.RawQuery, "resourceDisplayName") {
						http.Error(w, "resourceDisplayName is not supported", http.StatusBadRequest)
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"value": []map[string]any{{
						"id": "grant-1", "appRoleId": "role-1", "principalId": "user-1",
						"principalType": "User", "resourceId": "res-1",
					}}})
				default:
					http.NotFound(w, r)
				}
			})
			snap := &EntraSnapshot{}
			result := collectAppGrants(context.Background(), graph, snap, map[string]entraSPRow{
				"app-1": {ID: "sp-1", AppID: "app-1"},
			})
			if fallback && fallbackCalls != 1 {
				t.Fatalf("fallback calls = %d, want 1", fallbackCalls)
			}
			if len(snap.AppGrants) != 1 {
				t.Fatalf("grants = %+v, want one", snap.AppGrants)
			}
			grant := snap.AppGrants[0]
			if grant.GrantID != "grant-1" || grant.AppID != "app-1" || grant.ClientID != "sp-1" ||
				grant.GrantKind != "application" || grant.Permission != "User.Read.All" {
				t.Fatalf("grant = %+v", grant)
			}
			if result.State != "ready" {
				t.Fatalf("capability = %+v", result)
			}
			if failed, _ := result.Detail["failed_requests"].(int); failed != 0 {
				t.Fatalf("failed_requests = %d", failed)
			}
		})
	}
}

func TestCollectIntuneMatchesDeviceIDAndEntraObjectID(t *testing.T) {
	graph := newTestGraphClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.0/deviceManagement/managedDevices" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"value": []map[string]any{
			{"id": "managed-1", "azureADDeviceId": "obj-1", "deviceName": "BY-OBJECT", "complianceState": "compliant", "managementAgent": "mdm"},
			{"id": "managed-2", "azureADDeviceId": "aad-dev-2", "deviceName": "BY-DEVICE", "complianceState": "noncompliant", "managementAgent": "mdm"},
		}})
	})
	snap := &EntraSnapshot{
		Devices: []EntraDevice{
			{DeviceID: "aad-dev-1", Extra: map[string]any{"object_id": "obj-1"}},
			{DeviceID: "aad-dev-2", Extra: map[string]any{"object_id": "obj-2"}},
		},
	}
	index := map[string]int{
		"obj-1":     0,
		"aad-dev-1": 0,
		"obj-2":     1,
		"aad-dev-2": 1,
	}
	result := collectIntune(context.Background(), graph, snap, index)
	if result.State != "ready" || result.Detail["matched_devices"] != 2 {
		t.Fatalf("collectIntune result = %+v", result)
	}
	if snap.Devices[0].ManagementState != "mdm" || snap.Devices[1].ManagementState != "mdm" {
		t.Fatalf("device states = %+v", snap.Devices)
	}
	if snap.Devices[1].ComplianceState != "noncompliant" {
		t.Fatalf("matched state = %+v", snap.Devices[1])
	}
}
