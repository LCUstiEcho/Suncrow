package postex

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func formShell(probe string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "form", http.StatusBadRequest)
			return
		}
		if r.PostForm.Get("pass") != "secret" {
			http.Error(w, "auth", http.StatusForbidden)
			return
		}
		cmd := r.PostForm.Get("cmd")
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "cookie-1"})
		if strings.Contains(cmd, "OSPROBE") {
			_, _ = w.Write([]byte(probe))
			return
		}
		_, _ = w.Write([]byte("out:" + cmd))
	}
}

func TestFormTransportProbeExecAndCookies(t *testing.T) {
	srv := httptest.NewServer(formShell("%OS%"))
	defer srv.Close()
	conn := &db.WebShellConnection{
		URL: srv.URL, AuthParam: "pass", CmdParam: "cmd", TLSMode: "verify",
	}
	tr := NewFormTransport()
	dial := (&net.Dialer{}).DialContext
	rt := &Runtime{Password: "secret", Encoding: "utf-8", TargetOS: "linux"}

	probe, err := tr.Probe(context.Background(), conn, rt, dial)
	if err != nil {
		t.Fatal(err)
	}
	if probe.TargetOS != "linux" {
		t.Fatalf("TargetOS = %q, want linux", probe.TargetOS)
	}
	if rt.Cookies != "sid=cookie-1" {
		t.Fatalf("cookies = %q", rt.Cookies)
	}

	rt.Cwd = "/tmp/work dir"
	res, err := tr.Exec(context.Background(), conn, rt, "whoami", dial)
	if err != nil {
		t.Fatal(err)
	}
	want := `out:cd '/tmp/work dir' && whoami`
	if res.Output != want {
		t.Fatalf("output = %q, want %q", res.Output, want)
	}
	if res.OutputSHA256 == "" || res.Bytes == 0 {
		t.Fatalf("missing hash/size: %+v", res)
	}
}

func TestFormTransportWindowsOSDetection(t *testing.T) {
	srv := httptest.NewServer(formShell("Windows_NT"))
	defer srv.Close()
	conn := &db.WebShellConnection{URL: srv.URL, AuthParam: "pass", CmdParam: "cmd", TLSMode: "verify"}
	rt := &Runtime{Password: "secret"}
	probe, err := NewFormTransport().Probe(context.Background(), conn, rt, (&net.Dialer{}).DialContext)
	if err != nil {
		t.Fatal(err)
	}
	if probe.TargetOS != "windows" {
		t.Fatalf("TargetOS = %q, want windows", probe.TargetOS)
	}
}

func TestFormTransportRejectsRedirect(t *testing.T) {
	var target string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		formShell("%OS%")(w, r)
	}))
	defer srv.Close()
	target = srv.URL + "/shell"
	conn := &db.WebShellConnection{URL: srv.URL + "/redirect", AuthParam: "pass", CmdParam: "cmd", TLSMode: "verify"}
	rt := &Runtime{Password: "secret"}
	if _, err := NewFormTransport().Exec(context.Background(), conn, rt, "whoami", (&net.Dialer{}).DialContext); err == nil {
		t.Fatal("redirect was followed")
	}
}

func TestFormTransportRejectsCwdWithoutOS(t *testing.T) {
	conn := &db.WebShellConnection{URL: "http://127.0.0.1/shell", AuthParam: "pass", CmdParam: "cmd", TLSMode: "verify"}
	rt := &Runtime{Password: "secret", Cwd: "/tmp", TargetOS: "auto"}
	if _, err := NewFormTransport().Exec(context.Background(), conn, rt, "whoami", (&net.Dialer{}).DialContext); err == nil {
		t.Fatal("cwd with unresolved target_os was accepted")
	}
}
