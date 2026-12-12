package ingest

import (
	"strings"
	"testing"
)

func TestParseFingerprintxHTTP(t *testing.T) {
	res, err := Parse("fingerprintx-jsonl", strings.NewReader(`{"host":"app.example.com","ip":"198.51.100.10","port":443,"protocol":"https","tls":true,"transport":"tcp","version":"nginx/1.25.3","metadata":{"status":"200 OK","statusCode":200,"responseHeaders":{"Server":["nginx/1.25.3"]},"technologies":["nginx"],"cpes":["cpe:/a:igor_sysoev:nginx:1.25.3"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || res.Ports != 1 || res.Skipped != 0 {
		t.Fatalf("events=%d ports=%d skipped=%d", res.Events, res.Ports, res.Skipped)
	}
	if len(res.Assets) != 2 {
		t.Fatalf("assets = %+v", res.Assets)
	}
	service := res.Assets[0]
	if service.Type != "service" || service.URL != "https://app.example.com:443" ||
		service.ServiceName != "https" || service.ServiceProduct != "nginx" ||
		service.ServiceVersion != "1.25.3" || service.IP != "198.51.100.10" ||
		service.Port != 443 || service.Proto != "tcp" {
		t.Fatalf("service = %+v", service)
	}
	if len(service.ServiceCPE) != 1 || len(service.Technologies) != 1 ||
		service.StatusCode == nil || *service.StatusCode != 200 {
		t.Fatalf("enrichment = %+v", service)
	}
	if service.WebServer != "nginx/1.25.3" || len(service.ResponseHeaders["Server"]) != 1 {
		t.Fatalf("fingerprint inputs = %+v", service)
	}
	host := res.Assets[1]
	if host.Type != "ip" || len(host.OpenPorts) != 1 || host.OpenPorts[0].Port != 443 ||
		host.OpenPorts[0].Service != "https" {
		t.Fatalf("ip asset = %+v", host)
	}
	if !res.URLs()["https://app.example.com:443"] || !res.Hosts()["198.51.100.10"] {
		t.Fatalf("urls=%v hosts=%v", res.URLs(), res.Hosts())
	}
}

func TestParseFingerprintxNonHTTP(t *testing.T) {
	res, err := Parse("fingerprintx-jsonl", strings.NewReader(`
{"host":"db.example.com","ip":"198.51.100.11","port":22,"protocol":"ssh","transport":"tcp","metadata":{"banner":"SSH-2.0-OpenSSH_9.6","passwordAuthEnabled":false}}
{"ip":"198.51.100.12","port":3306,"service":"mysql","transport":"tcp","metadata":{"version":"8.0.36"}}
{"ip":"198.51.100.13","port":0,"protocol":"redis"}
not-json
`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 2 || res.Skipped != 2 || len(res.Assets) != 4 {
		t.Fatalf("events=%d skipped=%d assets=%+v", res.Events, res.Skipped, res.Assets)
	}
	ssh := res.Assets[0]
	if ssh.URL != "" || ssh.Domain != "db.example.com" || ssh.ServiceName != "ssh" || ssh.Port != 22 {
		t.Fatalf("ssh = %+v", ssh)
	}
	mysql := res.Assets[2]
	if mysql.ServiceName != "mysql" || mysql.ServiceVersion != "8.0.36" || mysql.ServiceProduct != "" {
		t.Fatalf("mysql = %+v", mysql)
	}
}

func TestParseFingerprintxIPOnlyHTTP(t *testing.T) {
	res, err := Parse("fingerprintx-jsonl", strings.NewReader(`{"ip":"127.0.0.1","port":8000,"protocol":"http","tls":false,"transport":"tcp","version":"SimpleHTTP/0.6 Python/3.13.12","metadata":{"status":"200 OK","statusCode":200,"server":"SimpleHTTP"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Assets) != 2 {
		t.Fatalf("assets = %+v", res.Assets)
	}
	service := res.Assets[0]
	if service.URL != "http://127.0.0.1:8000" || service.ServiceProduct != "SimpleHTTP" ||
		service.ServiceVersion != "0.6 Python/3.13.12" || service.StatusCode == nil || *service.StatusCode != 200 {
		t.Fatalf("service = %+v", service)
	}
}
