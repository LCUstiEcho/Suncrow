package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	assetIngestEventName = "asset.discovered"
	assetIngestUserAgent = "Suncrow-Ingest-Hook/1.0"
)

type assetIngestWebhookEnvelope struct {
	Event      string          `json:"event"`
	EventID    int64           `json:"event_id,omitempty"`
	DeliveryID int64           `json:"delivery_id,omitempty"`
	HookID     int64           `json:"hook_id"`
	HookName   string          `json:"hook_name"`
	Test       bool            `json:"test,omitempty"`
	SentAt     string          `json:"sent_at"`
	Asset      json.RawMessage `json:"asset"`
}

// assetIngestDispatcher drains the durable outbox. The batch size and the four
// delivery workers are deliberately small: passive scanning must never turn an
// asset discovery burst into unbounded outbound concurrency.
type assetIngestDispatcher struct {
	s      *Server
	client *http.Client
}

func newAssetIngestDispatcher(s *Server) *assetIngestDispatcher {
	return &assetIngestDispatcher{s: s, client: newAssetIngestHTTPClient()}
}

func assetIngestAllowLocal() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SUNCROW_INGEST_HOOK_ALLOW_LOCAL"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func hookIPAllowed(ip net.IP, allowLocal bool) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if ip.IsLoopback() {
		return allowLocal
	}
	return true
}

func newAssetIngestHTTPClient() *http.Client {
	allowLocal := assetIngestAllowLocal()
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 nil, // never route hook traffic through an operator proxy
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, candidate := range ips {
				if !hookIPAllowed(candidate.IP, allowLocal) {
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.IP.String(), port))
				if err == nil {
					return conn, nil
				}
			}
			return nil, fmt.Errorf("ingest hook host %q does not resolve to an allowed address", host)
		},
	}
	return &http.Client{
		Timeout:   70 * time.Second,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (d *assetIngestDispatcher) Run(ctx context.Context) {
	if d == nil || d.s == nil || d.s.m == nil || d.s.m.pg == nil {
		return
	}
	store := d.s.m.pg.AssetIngestHooks()
	lastRetention := time.Time{}
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		d.tick(ctx, store)
		if time.Since(lastRetention) > time.Hour {
			lastRetention = time.Now()
			if err := store.Retention(context.Background(), 30); err != nil {
				log.Printf("[asset-ingest] retention: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *assetIngestDispatcher) tick(ctx context.Context, store *db.AssetIngestStore) {
	if _, _, err := store.Fanout(ctx, 200); err != nil {
		log.Printf("[asset-ingest] fanout: %v", err)
	}
	claimed, err := store.ClaimDue(ctx, 20)
	if err != nil {
		log.Printf("[asset-ingest] claim: %v", err)
		return
	}
	if len(claimed) == 0 {
		return
	}
	workers := 4
	if len(claimed) < workers {
		workers = len(claimed)
	}
	var wg sync.WaitGroup
	jobs := make(chan int)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				d.deliverOne(ctx, store, claimed[idx])
			}
		}()
	}
	for i := range claimed {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}

func (d *assetIngestDispatcher) deliverOne(ctx context.Context, store *db.AssetIngestStore, item db.ClaimedAssetIngestDelivery) {
	if !item.Enabled {
		_ = store.MarkDeliveryFailed(ctx, item.ID, "hook disabled")
		return
	}
	body, err := buildAssetIngestBody(item, false)
	if err != nil {
		_ = store.MarkDeliveryFailed(ctx, item.ID, "encode payload: "+err.Error())
		return
	}
	cfg := &db.AssetIngestHookConfig{
		ID:          item.HookID,
		Name:        item.Name,
		URL:         item.URL,
		Secret:      item.Secret,
		Headers:     item.Headers,
		TimeoutMS:   item.TimeoutMS,
		MaxAttempts: item.MaxAttempts,
	}
	status, err := d.send(ctx, cfg, item.ID, body)
	if err == nil {
		if ferr := store.FinishDelivery(ctx, item.ID, true, status, "", item.MaxAttempts); ferr != nil {
			log.Printf("[asset-ingest] finish success delivery=%d: %v", item.ID, ferr)
		}
		return
	}
	log.Printf("[asset-ingest] delivery=%d hook=%d failed: %v", item.ID, item.HookID, err)
	if ferr := store.FinishDelivery(ctx, item.ID, false, status, err.Error(), item.MaxAttempts); ferr != nil {
		log.Printf("[asset-ingest] finish failure delivery=%d: %v", item.ID, ferr)
	}
}

// send performs one signed POST. It is also used by the "test hook" API, so a
// test exercises exactly the same signing and SSRF path as a real delivery.
func (d *assetIngestDispatcher) send(ctx context.Context, cfg *db.AssetIngestHookConfig, deliveryID int64, body []byte) (int, error) {
	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if timeout > 60*time.Second {
		timeout = 60 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.URL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	for name, value := range cfg.Headers {
		req.Header.Set(name, value)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", assetIngestUserAgent)
	req.Header.Set("X-Suncrow-Event", assetIngestEventName)
	req.Header.Set("X-Suncrow-Hook", strconv.FormatInt(cfg.ID, 10))
	if deliveryID > 0 {
		req.Header.Set("X-Suncrow-Delivery", strconv.FormatInt(deliveryID, 10))
	}
	if cfg.Secret != "" {
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(cfg.Secret))
		mac.Write([]byte(timestamp))
		mac.Write([]byte("."))
		mac.Write(body)
		req.Header.Set("X-Suncrow-Timestamp", timestamp)
		req.Header.Set("X-Suncrow-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	preview, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(preview))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		if msg == "" {
			return resp.StatusCode, fmt.Errorf("hook returned HTTP %d", resp.StatusCode)
		}
		return resp.StatusCode, fmt.Errorf("hook returned HTTP %d: %s", resp.StatusCode, msg)
	}
	return resp.StatusCode, nil
}

func buildAssetIngestBody(item db.ClaimedAssetIngestDelivery, test bool) ([]byte, error) {
	envelope := assetIngestWebhookEnvelope{
		Event:      assetIngestEventName,
		EventID:    item.EventID,
		DeliveryID: item.ID,
		HookID:     item.HookID,
		HookName:   item.Name,
		Test:       test,
		SentAt:     time.Now().UTC().Format(time.RFC3339),
		Asset:      json.RawMessage(item.Payload),
	}
	if len(envelope.Asset) == 0 {
		envelope.Asset = json.RawMessage(`{}`)
	}
	return json.Marshal(envelope)
}

func buildAssetIngestTestBody(cfg *db.AssetIngestHookConfig) ([]byte, error) {
	asset, _ := json.Marshal(map[string]any{
		"id":          0,
		"type":        "subdomain",
		"domain":      "hook-test.suncrow.invalid",
		"root_domain": "suncrow.invalid",
		"source":      "manual-test",
	})
	envelope := assetIngestWebhookEnvelope{
		Event:    assetIngestEventName,
		HookID:   cfg.ID,
		HookName: cfg.Name,
		Test:     true,
		SentAt:   time.Now().UTC().Format(time.RFC3339),
		Asset:    asset,
	}
	return json.Marshal(envelope)
}
