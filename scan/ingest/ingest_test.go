package ingest

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReadSubfinderSkipsCommentsAndInvalidLines(t *testing.T) {
	res, err := Parse("subfinder-plain", strings.NewReader(`
# comment
WWW.Example.COM
www.example.com.

not a host!
api.example.com
`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 3 || len(res.Assets) != 3 || res.Skipped != 1 {
		t.Fatalf("events=%d assets=%d skipped=%d", res.Events, len(res.Assets), res.Skipped)
	}
	if len(res.Facts) != 3 || res.Facts[0].Source != FactSourceToolOutput {
		t.Fatalf("facts = %+v", res.Facts)
	}
	if !res.Hosts()["www.example.com"] || !res.Hosts()["api.example.com"] {
		t.Fatalf("hosts = %v", res.Hosts())
	}
}

func TestReadNaabuJSONL(t *testing.T) {
	res, err := Parse("naabu-jsonl", strings.NewReader(`
{"host":"app.example.com","ip":"198.51.100.10","port":443}
{"host":"app.example.com","port":8443}
{"host":"bad.example.com","port":0}
not-json
`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 2 || res.Ports != 2 || res.Skipped != 2 {
		t.Fatalf("events=%d ports=%d skipped=%d", res.Events, res.Ports, res.Skipped)
	}
	if len(res.Assets) != 2 {
		t.Fatalf("assets = %+v", res.Assets)
	}
	if res.Assets[0].Type != "ip" || res.Assets[0].IP != "198.51.100.10" ||
		len(res.Assets[0].OpenPorts) != 1 || res.Assets[0].OpenPorts[0].Port != 443 {
		t.Fatalf("first asset = %+v", res.Assets[0])
	}
}

func TestReadRustscanGreppable(t *testing.T) {
	res, err := Parse("rustscan-greppable", strings.NewReader(`
app.example.com -> [80,443]
198.51.100.10 -> [22]
app.example.com -> [8443,443]
not rustscan output
`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 4 || res.Ports != 4 || res.Skipped != 1 {
		t.Fatalf("events=%d ports=%d skipped=%d", res.Events, res.Ports, res.Skipped)
	}
	if len(res.Assets) != 2 {
		t.Fatalf("assets = %+v", res.Assets)
	}
	if res.Assets[0].Type != "ip" || res.Assets[0].IP != "app.example.com" ||
		len(res.Assets[0].OpenPorts) != 3 ||
		res.Assets[0].OpenPorts[0].Port != 80 ||
		res.Assets[0].OpenPorts[1].Port != 443 ||
		res.Assets[0].OpenPorts[2].Port != 8443 {
		t.Fatalf("first asset = %+v", res.Assets[0])
	}
	if res.Assets[1].IP != "198.51.100.10" || len(res.Assets[1].OpenPorts) != 1 ||
		res.Assets[1].OpenPorts[0].Port != 22 {
		t.Fatalf("second asset = %+v", res.Assets[1])
	}
}

func TestReadKatanaJSONL(t *testing.T) {
	res, err := Parse("katana-jsonl", strings.NewReader(`
{"url":"https://user:pass@app.example.com/admin?x=1"}
{"url":"javascript:alert(1)"}
{"url":""}
`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || len(res.Assets) != 1 || res.Skipped != 2 {
		t.Fatalf("events=%d assets=%+v skipped=%d", res.Events, res.Assets, res.Skipped)
	}
	if res.Assets[0].URL != "https://app.example.com/admin?x=1" {
		t.Fatalf("userinfo not stripped: %q", res.Assets[0].URL)
	}
	if !res.URLs()["https://app.example.com/admin?x=1"] {
		t.Fatalf("urls = %v", res.URLs())
	}
}

func TestReadHttpxJSONLEnrichmentAndSafety(t *testing.T) {
	res, err := Parse("httpx-jsonl", strings.NewReader(`
{"url":"https://user:pass@www.example.com/","status_code":200,"title":"Example","tech":["nginx","react"],"webserver":"nginx","cdn_name":"cdn-x","jarm_hash":"jarm-1","hash":{"body_mmh3":"1972340803","header_mmh3":"-900202037"},"content_length":42,"ip":"198.51.100.20","tls":{"version":"TLSv1.3"}}
{"url":"ftp://www.example.com/"}
not-json
`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || len(res.Assets) != 1 || res.Skipped != 2 {
		t.Fatalf("events=%d assets=%+v skipped=%d", res.Events, res.Assets, res.Skipped)
	}
	a := res.Assets[0]
	if a.URL != "https://www.example.com/" || a.WebServer != "nginx" || a.CDNName != "cdn-x" ||
		a.JARM != "jarm-1" || a.IP != "198.51.100.20" || a.StatusCode == nil || *a.StatusCode != 200 ||
		a.ResponseBodyHash != "1972340803" || a.ContentLength == nil || *a.ContentLength != 42 ||
		len(a.Technologies) != 2 || len(a.TLS) == 0 {
		t.Fatalf("asset = %+v", a)
	}
	if strings.Contains(res.Facts[0].Detail, "pass") {
		t.Fatalf("fact leaked userinfo: %s", res.Facts[0].Detail)
	}
}

func TestFaviconURLPrefersAbsoluteAndResolvesPath(t *testing.T) {
	if got := faviconURL("https://app.example.com/login", "https://cdn.example.com/i.png", "/favicon.ico"); got != "https://cdn.example.com/i.png" {
		t.Fatalf("absolute favicon = %q", got)
	}
	if got := faviconURL("http://app.example.com/login", "", "/static/favicon.ico"); got != "http://app.example.com/static/favicon.ico" {
		t.Fatalf("resolved favicon = %q", got)
	}
	for _, bad := range []string{"javascript:alert(1)", "data:image/png;base64,AA", "favicon.ico"} {
		if got := faviconURL("https://app.example.com/", bad, bad); got != "" {
			t.Fatalf("faviconURL(%q) = %q, want empty", bad, got)
		}
	}
}

func TestReadHttpxJSONLKeepsFaviconURL(t *testing.T) {
	res, err := Parse("httpx-jsonl", strings.NewReader(`
{"url":"https://app.example.com/","favicon":"-123","favicon_url":"https://app.example.com/icon.png"}
{"url":"https://other.example.com/","favicon":"456","favicon_path":"/fav.ico"}
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Assets) != 2 {
		t.Fatalf("assets = %+v", res.Assets)
	}
	if res.Assets[0].FaviconURL != "https://app.example.com/icon.png" {
		t.Fatalf("absolute favicon = %q", res.Assets[0].FaviconURL)
	}
	if res.Assets[1].FaviconURL != "https://other.example.com/fav.ico" {
		t.Fatalf("path favicon = %q", res.Assets[1].FaviconURL)
	}
}

func TestReadHttpxJSONLCarriesBoundedFingerprintInputs(t *testing.T) {
	longBody := strings.Repeat("A", maxBodyPreviewBytes+10)
	line := `{"url":"https://app.example.com/","status_code":200,"title":"App","header":{"Server":"nginx/1.24"},"body_preview":"` + longBody + `"}`
	res, err := Parse("httpx-jsonl", strings.NewReader(line))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Assets) != 1 {
		t.Fatalf("assets = %+v", res.Assets)
	}
	a := res.Assets[0]
	if got := a.ResponseHeaders["Server"]; len(got) != 1 || got[0] != "nginx/1.24" {
		t.Fatalf("headers = %+v", a.ResponseHeaders)
	}
	if len(a.ResponseBodyPreview) != maxBodyPreviewBytes {
		t.Fatalf("body preview length = %d, want %d", len(a.ResponseBodyPreview), maxBodyPreviewBytes)
	}
}

func TestApplyMatchInputsEnforcesBounds(t *testing.T) {
	a := &Asset{}
	headers := map[string][]string{}
	for i := 0; i < maxResponseHeaderCount+10; i++ {
		headers[strings.Repeat("X", i+1)] = []string{"v"}
	}
	a.ApplyMatchInputs(headers, strings.Repeat("b", maxBodyPreviewBytes+1))
	if len(a.ResponseHeaders) > maxResponseHeaderCount {
		t.Fatalf("headers = %d, want at most %d", len(a.ResponseHeaders), maxResponseHeaderCount)
	}
	if len(a.ResponseBodyPreview) != maxBodyPreviewBytes {
		t.Fatalf("body preview length = %d", len(a.ResponseBodyPreview))
	}
}

func TestAssetJSONOmitsMatchingInputs(t *testing.T) {
	a := Asset{
		Type:                "service",
		URL:                 "https://app.example.com/",
		ResponseHeaders:     map[string][]string{"Server": {"nginx"}},
		ResponseBodyPreview: "secret body preview",
	}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"response_headers", "response_body_preview", "secret body"} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("asset JSON leaked %q: %s", key, raw)
		}
	}
}

func TestBoundedBodyPreviewKeepsValidUTF8(t *testing.T) {
	body := strings.Repeat("a", maxBodyPreviewBytes-2) + "中文"
	got := boundedBodyPreview(body)
	if len(got) > maxBodyPreviewBytes || !utf8.ValidString(got) {
		t.Fatalf("preview bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
}

func TestReadHttpxJSONLParsesRawBodyBeyondLegacyLineLimit(t *testing.T) {
	marker := `<script src="/static/acme-console.js"></script>`
	body := strings.Repeat(`<div class="pad">menu</div>`, 8000) + marker
	line, err := json.Marshal(map[string]any{
		"url": "https://app.example.com/", "status_code": 200, "body_preview": body,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(line) <= 64<<10 {
		t.Fatalf("fixture line length = %d, want > 64 KiB", len(line))
	}
	res, err := Parse("httpx-jsonl", strings.NewReader(string(line)+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Oversized != 0 || len(res.Assets) != 1 {
		t.Fatalf("oversized=%d assets=%d", res.Oversized, len(res.Assets))
	}
	if got := res.Assets[0].ResponseBodyPreview; !strings.Contains(got, marker) {
		t.Fatalf("raw body marker missing (len=%d)", len(got))
	}
}

func TestReadNucleiJSONLProducesCandidateNotFinding(t *testing.T) {
	res, err := Parse("nuclei-jsonl", strings.NewReader(`
{"template-id":"CVE-2026-0001","info":{"name":"Example RCE","severity":"HIGH"},"host":"https://user:pass@app.example.com","matched-at":"https://app.example.com/x","matcher-name":"body","extracted-results":["root"]}
{"template-id":"","info":{"name":"bad"},"host":"app.example.com"}
`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || len(res.Candidates) != 1 || res.Skipped != 1 {
		t.Fatalf("events=%d candidates=%+v skipped=%d", res.Events, res.Candidates, res.Skipped)
	}
	c := res.Candidates[0]
	if c.AssetKey != "app.example.com" || c.TemplateID != "CVE-2026-0001" || c.Severity != "high" ||
		c.Title != "Example RCE" || len(c.Data) == 0 {
		t.Fatalf("candidate = %+v", c)
	}
	if len(res.Assets) != 1 || res.Assets[0].URL != "https://app.example.com" {
		t.Fatalf("assets = %+v", res.Assets)
	}
	if strings.Contains(string(c.Data), "pass") {
		t.Fatalf("candidate data leaked userinfo: %s", c.Data)
	}
}

func TestReadNmapAndFfuf(t *testing.T) {
	nmap := `<nmaprun><host><status state="up"/><address addr="198.51.100.30" addrtype="ipv4"/>` +
		`<hostnames><hostname name="www.example.com" type="user"/></hostnames>` +
		`<ports><port protocol="tcp" portid="443"><state state="open"/>` +
		`<service name="https" product="nginx" version="1.25"><cpe>cpe:/a:igor_sysoev:nginx:1.25</cpe></service></port></ports></host></nmaprun>`
	res, err := Parse("nmap-xml", strings.NewReader(nmap))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || res.Ports != 1 || len(res.Assets) != 2 || len(res.Facts) != 1 {
		t.Fatalf("nmap events=%d ports=%d assets=%+v facts=%+v", res.Events, res.Ports, res.Assets, res.Facts)
	}
	if !res.URLs()["https://198.51.100.30:443"] {
		t.Fatalf("urls = %v", res.URLs())
	}
	var webService *Asset
	for i := range res.Assets {
		if res.Assets[i].Type == "service" {
			webService = &res.Assets[i]
		}
	}
	if webService == nil || webService.ServiceProduct != "nginx" || webService.ServiceVersion != "1.25" ||
		len(webService.ServiceCPE) != 1 || webService.ServiceCPE[0] != "cpe:/a:igor_sysoev:nginx:1.25" {
		t.Fatalf("nmap service fingerprint = %+v", webService)
	}

	ffuf := `{"results":[{"input":{"FUZZ":"admin"},"status":200,"length":12,"url":"http://example.com/admin"},` +
		`{"input":{},"status":0,"url":"not-a-url"}]}`
	res, err = Parse("ffuf-json", strings.NewReader(ffuf))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || len(res.Assets) != 1 || res.Skipped != 1 {
		t.Fatalf("ffuf events=%d assets=%+v skipped=%d", res.Events, res.Assets, res.Skipped)
	}
	if res.Assets[0].URL != "http://example.com/admin" {
		t.Fatalf("ffuf asset = %+v", res.Assets[0])
	}
}

func TestReadNmapUDPPortProtocol(t *testing.T) {
	nmap := `<nmaprun><host><status state="up"/><address addr="198.51.100.31" addrtype="ipv4"/>` +
		`<ports><port protocol="udp" portid="53"><state state="open"/><service name="domain"/></port>` +
		`<port protocol="udp" portid="161"><state state="open"/><service name="snmp"/></port></ports></host></nmaprun>`
	res, err := Parse("nmap-xml", strings.NewReader(nmap))
	if err != nil {
		t.Fatal(err)
	}
	var ipAsset *Asset
	for i := range res.Assets {
		if res.Assets[i].Type == "ip" {
			ipAsset = &res.Assets[i]
		}
	}
	if ipAsset == nil || len(ipAsset.OpenPorts) != 2 {
		t.Fatalf("ip asset = %+v", ipAsset)
	}
	for _, port := range ipAsset.OpenPorts {
		if port.Protocol != "udp" {
			t.Fatalf("port %d protocol = %q, want udp", port.Port, port.Protocol)
		}
	}
}

func TestReadNmapSMBOsDiscoveryWorkgroupAndAD(t *testing.T) {
	nmap := `<nmaprun><host><status state="up"/><address addr="198.51.100.32" addrtype="ipv4"/>` +
		`<hostscript><script id="smb-os-discovery" output="` +
		`OS: Windows Server 2019 Standard 17763&#xa;` +
		`Computer name: DC01&#xa;` +
		`NetBIOS computer name: DC01\\x00&#xa;` +
		`Domain name: northstar.test&#xa;` +
		`Forest name: northstar.test&#xa;` +
		`FQDN: dc01.northstar.test&#xa;` +
		`NetBIOS domain name: NORTHSTAR"/></hostscript></host></nmaprun>`
	res, err := Parse("nmap-xml", strings.NewReader(nmap))
	if err != nil {
		t.Fatal(err)
	}
	var ipAsset *Asset
	for i := range res.Assets {
		if res.Assets[i].Type == "ip" {
			ipAsset = &res.Assets[i]
		}
	}
	if ipAsset == nil {
		t.Fatalf("missing ip asset: %+v", res.Assets)
	}
	if ipAsset.ADDomain != "northstar.test" || ipAsset.JoinState != "ad_domain" || ipAsset.Workgroup != "" {
		t.Fatalf("AD smb discovery = %+v", ipAsset)
	}
	if ipAsset.OperatingSystem != "Windows Server 2019 Standard 17763" {
		t.Fatalf("os = %q", ipAsset.OperatingSystem)
	}
	if len(ipAsset.Hostnames) == 0 || len(ipAsset.BoundDomains) == 0 {
		t.Fatalf("hostnames=%v bound=%v", ipAsset.Hostnames, ipAsset.BoundDomains)
	}
	foundFQDN := false
	for _, name := range ipAsset.BoundDomains {
		if name == "dc01.northstar.test" {
			foundFQDN = true
		}
	}
	if !foundFQDN {
		t.Fatalf("SMB FQDN missing from bound domains: %v", ipAsset.BoundDomains)
	}

	workgroupNmap := `<nmaprun><host><status state="up"/><address addr="198.51.100.33" addrtype="ipv4"/>` +
		`<ports><port protocol="tcp" portid="445"><state state="open"/><service name="microsoft-ds"/>` +
		`<script id="smb-os-discovery" output="OS: Windows 11 Pro&#xa;Computer name: LAB-PC&#xa;Workgroup: LABWORK&#xa;Domain name: WORKGROUP"/></port></ports>` +
		`</host></nmaprun>`
	res, err = Parse("nmap-xml", strings.NewReader(workgroupNmap))
	if err != nil {
		t.Fatal(err)
	}
	var workgroupAsset *Asset
	for i := range res.Assets {
		if res.Assets[i].Type == "ip" {
			workgroupAsset = &res.Assets[i]
		}
	}
	if workgroupAsset == nil || workgroupAsset.JoinState != "workgroup" {
		t.Fatalf("workgroup asset = %+v", workgroupAsset)
	}
	if workgroupAsset.Workgroup != "WORKGROUP" && workgroupAsset.Workgroup != "LABWORK" {
		t.Fatalf("workgroup name = %q", workgroupAsset.Workgroup)
	}
}

func TestParseRejectsUnknownFormat(t *testing.T) {
	if _, err := Parse("made-up", strings.NewReader("")); err == nil {
		t.Fatal("unknown format accepted")
	}
}

func TestReadURLsPlainDeduplicates(t *testing.T) {
	res, err := Parse("urls-plain", strings.NewReader(`
https://app.example.com/login?id=1
https://app.example.com/login?id=1
not a url
https://user:pass@api.example.com/v1
`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 2 || len(res.Assets) != 2 || res.Skipped != 2 {
		t.Fatalf("events=%d assets=%+v skipped=%d", res.Events, res.Assets, res.Skipped)
	}
	for _, asset := range res.Assets {
		if strings.Contains(asset.URL, "user:pass") {
			t.Fatalf("userinfo kept: %s", asset.URL)
		}
	}
}

func TestFilterURLAssetsScopeStaticAndCap(t *testing.T) {
	res, err := Parse("urls-plain", strings.NewReader(`
https://app.example.com/a
https://deep.app.example.com/b
https://evil-example.com/c
https://example.com/logo.png
https://example.com/style.css
https://example.com/app.js
`))
	if err != nil {
		t.Fatal(err)
	}
	res.FilterURLAssets([]string{"example.com"}, true, 3)
	if len(res.Assets) != 3 {
		t.Fatalf("assets = %+v", res.Assets)
	}
	var hosts []string
	for _, asset := range res.Assets {
		hosts = append(hosts, asset.URL)
	}
	joined := strings.Join(hosts, " ")
	if strings.Contains(joined, "evil-example.com") {
		t.Fatalf("out-of-scope host kept: %s", joined)
	}
	if strings.Contains(joined, ".png") || strings.Contains(joined, ".css") {
		t.Fatalf("static resource kept: %s", joined)
	}

	res.FilterURLAssets([]string{"example.com"}, true, 1)
	if len(res.Assets) != 1 || !res.Truncated {
		t.Fatalf("cap not applied: assets=%+v truncated=%v", res.Assets, res.Truncated)
	}

	// Active crawl stages pass http_url targets, not bare domains.
	res, err = Parse("rad-text", strings.NewReader(`
GET https://app.example.com/a
GET https://example.com/b
GET https://198.51.100.7/c
`))
	if err != nil {
		t.Fatal(err)
	}
	res.FilterURLAssets([]string{"https://app.example.com/start", "https://198.51.100.7/"}, true, 10)
	if len(res.Assets) != 2 {
		t.Fatalf("URL inputs not normalized to hosts: %+v", res.Assets)
	}
	if !res.URLs()["https://198.51.100.7/c"] {
		t.Fatalf("exact IP target was dropped: %+v", res.Assets)
	}
}

func TestRedactCandidateSecretsMasksValues(t *testing.T) {
	res, err := Parse("nuclei-jsonl", strings.NewReader(`{"template-id":"expose-key","info":{"name":"Key","severity":"high"},"host":"https://app.example.com","matched-at":"https://app.example.com/config?token=abcdefghijklmnop","extracted-results":["AKIAIOSFODNN7EXAMPLE"]}`))
	if err != nil {
		t.Fatal(err)
	}
	res.RedactCandidateSecrets()
	data := string(res.Candidates[0].Data)
	if strings.Contains(data, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(data, "abcdefghijklmnop") {
		t.Fatalf("plaintext secret survived: %s", data)
	}
	if !strings.Contains(data, `"redacted":true`) || !strings.Contains(data, "extracted_hashes") {
		t.Fatalf("redaction markers missing: %s", data)
	}
	if !strings.Contains(data, "AKIA***MPLE") {
		t.Fatalf("mask shape wrong: %s", data)
	}
}

func TestParseTrufflehogJSONL(t *testing.T) {
	res, err := Parse("trufflehog-jsonl", strings.NewReader(`{"DetectorName":"AWS","DecoderName":"PLAIN","Verified":false,"suncrow_secret_preview":"AKIA***MPLE","suncrow_secret_sha256":"0123456789abcdef","suncrow_source_url":"https://app.example.com/app.js","SourceMetadata":{"Data":{"Filesystem":{"file":"https://app.example.com/app.js","line":12}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 1 || len(res.Assets) != 1 {
		t.Fatalf("candidates=%+v assets=%+v", res.Candidates, res.Assets)
	}
	c := res.Candidates[0]
	if c.AssetKey != "app.example.com" || c.TemplateID != "trufflehog-aws" || c.Severity != "medium" {
		t.Fatalf("candidate = %+v", c)
	}
	data := string(c.Data)
	if !strings.Contains(data, "AKIA***MPLE") || !strings.Contains(data, "0123456789abcdef") ||
		!strings.Contains(data, `"redacted":true`) || strings.Contains(data, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("candidate data = %s", data)
	}
}

func TestParseTrufflehogSkipsUnknownSource(t *testing.T) {
	res, err := Parse("trufflehog-jsonl", strings.NewReader(`{"DetectorName":"AWS","suncrow_secret_sha256":"abc","SourceMetadata":{"Data":{"Filesystem":{"file":"/work/secret-input/1.bin","line":1}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 0 || res.Skipped != 1 {
		t.Fatalf("res = %+v", res)
	}
}
