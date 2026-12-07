package linkclient

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/LCUstiEcho/suncrow/link"
	"github.com/LCUstiEcho/suncrow/sandbox"
)

func TestRunnerHTTPStreamCarriesRunnerAPIToWorker(t *testing.T) {
	workerConn, panelConn := net.Pipe()
	workerSession, err := yamux.Client(workerConn, nil)
	if err != nil {
		t.Fatal(err)
	}
	panelSession, err := yamux.Server(panelConn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer workerSession.Close()
	defer panelSession.Close()

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+sandbox.LinkRunnerToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sandbox.HealthResponse{
			OK: true, Docker: true, Workers: 1, Version: "test",
		})
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveRunnerHTTPStreams(ctx, workerSession, testIdentity("worker"), handler)

	tr := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			stream, err := panelSession.OpenStream()
			if err != nil {
				return nil, err
			}
			if err := link.WriteStreamHeader(stream, link.StreamKindHTTP, map[string]any{"v": 1}); err != nil {
				_ = stream.Close()
				return nil, err
			}
			return stream, nil
		},
	}
	client := sandbox.NewClientWithTransport("http://worker", sandbox.LinkRunnerToken, tr)
	hctx, hcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer hcancel()
	h, err := client.Health(hctx)
	if err != nil {
		t.Fatal(err)
	}
	if !h.OK || !h.Docker || h.Version != "test" {
		t.Fatalf("health = %+v", h)
	}
}

func TestRunnerHTTPStreamLimitDoesNotUseTaskCapacity(t *testing.T) {
	cases := []struct {
		capacity int
		want     int
	}{
		{0, 16},
		{1, 16},
		{4, 16},
		{8, 32},
		{64, 128},
	}
	for _, tc := range cases {
		if got := runnerHTTPStreamLimit(tc.capacity); got != tc.want {
			t.Errorf("runnerHTTPStreamLimit(%d) = %d, want %d", tc.capacity, got, tc.want)
		}
	}
}
