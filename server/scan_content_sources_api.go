package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/server/perm"
)

const (
	scanContentSourceIndexMaxBytes = 4 << 20
	scanContentSourcePackageMax    = 16 << 20
)

func (s *Server) registerScanContentSourceRoutes(mux *apiMux) {
	s.handle(mux, "GET /api/scan/content/sources", perm.Operate, s.listScanContentSources)
	s.handle(mux, "POST /api/scan/content/sources", perm.SystemAdmin, s.createScanContentSource)
	s.handle(mux, "PATCH /api/scan/content/sources/{id}", perm.SystemAdmin, s.updateScanContentSource)
	s.handle(mux, "POST /api/scan/content/sources/{id}/delete", perm.SystemAdmin, s.deleteScanContentSource)
	s.handle(mux, "POST /api/scan/content/sources/{id}/sync", perm.SystemAdmin, s.syncScanContentSource)
	s.handle(mux, "GET /api/scan/content/sources/{id}/entries", perm.Operate, s.listScanContentSourceEntries)
}

type scanContentSourceInput struct {
	Name      string `json:"name"`
	IndexURL  string `json:"index_url"`
	PublicKey string `json:"public_key"`
	AllowHTTP bool   `json:"allow_http"`
	Enabled   bool   `json:"enabled"`
}

func (s *Server) scanContentSourceStore() (*db.ScanStore, bool) {
	store := s.scanStore()
	return store, store != nil
}

func (s *Server) listScanContentSources(w http.ResponseWriter, _ *http.Request) {
	store, ok := s.scanContentSourceStore()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	items, err := store.ListScanContentSources()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": items, "count": len(items)})
}

func (s *Server) createScanContentSource(w http.ResponseWriter, r *http.Request) {
	store, ok := s.scanContentSourceStore()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	var input scanContentSourceInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	item, err := store.CreateScanContentSource(input.Name, input.IndexURL, input.PublicKey,
		input.AllowHTTP, input.Enabled, s.approver(r))
	switch {
	case errors.Is(err, db.ErrContentSourceInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusCreated, map[string]any{"source": item})
	}
}

func (s *Server) updateScanContentSource(w http.ResponseWriter, r *http.Request) {
	store, ok := s.scanContentSourceStore()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid source id")
		return
	}
	var input scanContentSourceInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	item, err := store.UpdateScanContentSource(id, input.Name, input.IndexURL, input.PublicKey,
		input.AllowHTTP, input.Enabled)
	switch {
	case errors.Is(err, db.ErrContentSourceInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrContentSourceMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"source": item})
	}
}

func (s *Server) deleteScanContentSource(w http.ResponseWriter, r *http.Request) {
	store, ok := s.scanContentSourceStore()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid source id")
		return
	}
	err = store.DeleteScanContentSource(id)
	switch {
	case errors.Is(err, db.ErrContentSourceMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
	}
}

func (s *Server) listScanContentSourceEntries(w http.ResponseWriter, r *http.Request) {
	store, ok := s.scanContentSourceStore()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid source id")
		return
	}
	if _, err := store.GetScanContentSource(id); err != nil {
		if errors.Is(err, db.ErrContentSourceMissing) {
			writeErr(w, http.StatusNotFound, err.Error())
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	items, err := store.ListScanContentSourceEntries(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": items, "count": len(items)})
}

func (s *Server) syncScanContentSource(w http.ResponseWriter, r *http.Request) {
	store, ok := s.scanContentSourceStore()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid source id")
		return
	}
	source, err := store.GetScanContentSource(id)
	if err != nil {
		if errors.Is(err, db.ErrContentSourceMissing) {
			writeErr(w, http.StatusNotFound, err.Error())
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	if !source.Enabled {
		writeErr(w, http.StatusBadRequest, "scan content source is disabled")
		return
	}
	body, err := fetchScanContentSourceDocument(r.Context(), source.IndexURL, source.AllowHTTP,
		scanContentSourceIndexMaxBytes)
	if err != nil {
		_ = store.TouchScanContentSourceSync(id, err.Error())
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	var doc scan.ContentSourceIndex
	if err := json.Unmarshal(body, &doc); err != nil {
		_ = store.TouchScanContentSourceSync(id, err.Error())
		writeErr(w, http.StatusBadRequest, "invalid content index: "+err.Error())
		return
	}
	doc.Normalize()
	if err := doc.Validate(); err != nil {
		_ = store.TouchScanContentSourceSync(id, err.Error())
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := doc.Verify(source.PublicKey); err != nil {
		_ = store.TouchScanContentSourceSync(id, err.Error())
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	summary := db.ScanContentSourceSyncSummary{SourceID: id, Entries: len(doc.Entries)}
	errs := make([]string, 0)
	for _, entry := range doc.Entries {
		if err := scan.ValidateContentSourceURL(entry.PackageURL, source.AllowHTTP); err != nil {
			summary.Failed++
			entryErr := fmt.Errorf("%s: %w", entry.Slug, err)
			errs = appendContentSourceError(errs, entryErr)
			_ = store.RecordScanContentSourceEntry(failedContentSourceEntry(id, entry, entryErr.Error()))
			continue
		}
		previous, err := store.GetScanContentSourceEntry(id, entry.Slug, entry.Version)
		if err != nil {
			summary.Failed++
			errs = appendContentSourceError(errs, err)
			_ = store.RecordScanContentSourceEntry(failedContentSourceEntry(id, entry, err.Error()))
			continue
		}
		if previous != nil && previous.PackageSHA256 != "" &&
			!strings.EqualFold(previous.PackageSHA256, entry.PackageSHA256) {
			summary.Failed++
			err := fmt.Errorf("%s@%s: package digest changed; publish a new version", entry.Slug, entry.Version)
			errs = appendContentSourceError(errs, err)
			_ = store.RecordScanContentSourceEntry(failedContentSourceEntry(id, entry, err.Error()))
			continue
		}
		body, err := fetchScanContentSourceDocument(r.Context(), entry.PackageURL,
			source.AllowHTTP, scanContentSourcePackageMax)
		if err != nil {
			summary.Failed++
			errs = appendContentSourceError(errs, fmt.Errorf("%s@%s: %w", entry.Slug, entry.Version, err))
			_ = store.RecordScanContentSourceEntry(failedContentSourceEntry(id, entry, err.Error()))
			continue
		}
		sum := sha256.Sum256(body)
		if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, entry.PackageSHA256) {
			summary.Failed++
			err := fmt.Errorf("%s@%s: package sha256 mismatch", entry.Slug, entry.Version)
			errs = appendContentSourceError(errs, err)
			_ = store.RecordScanContentSourceEntry(failedContentSourceEntry(id, entry, err.Error()))
			continue
		}
		result, err := importScanContentPackage(store, entry.Kind, entry.Slug, entry.Version,
			path.Base(entry.PackageURL), body, s.approver(r))
		if err != nil {
			summary.Failed++
			errs = appendContentSourceError(errs, fmt.Errorf("%s@%s: %w", entry.Slug, entry.Version, err))
			_ = store.RecordScanContentSourceEntry(failedContentSourceEntry(id, entry, err.Error()))
			continue
		}
		status := "imported"
		if result.Failed > 0 {
			status = "failed"
			summary.Failed++
			errs = appendContentSourceError(errs, fmt.Errorf("%s@%s: %d content entries failed", entry.Slug, entry.Version, result.Failed))
		} else if result.Created == 0 && result.Skipped > 0 {
			status = "skipped"
			summary.Skipped++
		} else {
			summary.Imported++
		}
		summary.Created += result.Created
		record := db.ScanContentSourceEntry{
			SourceID: id, Slug: entry.Slug, Name: entry.Name, Kind: entry.Kind,
			Version: entry.Version, PackageURL: entry.PackageURL,
			PackageSHA256: entry.PackageSHA256, SizeBytes: int64(len(body)),
			License: entry.License, SourceURL: entry.SourceURL, Description: entry.Description,
			Status: status, ContentCreated: result.Created, ContentSkipped: result.Skipped,
			ContentFailed: result.Failed,
		}
		if len(result.Errors) > 0 {
			record.Error = strings.Join(result.Errors, "; ")
		}
		if err := store.RecordScanContentSourceEntry(record); err != nil {
			summary.Failed++
			errs = appendContentSourceError(errs, err)
		}
	}
	lastError := strings.Join(errs, " | ")
	if len(errs) > 8 {
		lastError = strings.Join(errs[:8], " | ")
	}
	if err := store.TouchScanContentSourceSync(id, lastError); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"summary": summary, "errors": errs})
}

func failedContentSourceEntry(sourceID int64, entry scan.ContentSourceIndexEntry, message string) db.ScanContentSourceEntry {
	return db.ScanContentSourceEntry{
		SourceID: sourceID, Slug: entry.Slug, Name: entry.Name, Kind: entry.Kind,
		Version: entry.Version, PackageURL: entry.PackageURL,
		PackageSHA256: entry.PackageSHA256, SizeBytes: entry.SizeBytes,
		License: entry.License, SourceURL: entry.SourceURL, Description: entry.Description,
		Status: "failed", Error: message,
	}
}

func appendContentSourceError(errs []string, err error) []string {
	if err == nil {
		return errs
	}
	if len(errs) < 20 {
		errs = append(errs, err.Error())
	}
	return errs
}

func fetchScanContentSourceDocument(ctx context.Context, rawURL string, allowHTTP bool, maxBytes int64) ([]byte, error) {
	if err := scan.ValidateContentSourceURL(rawURL, allowHTTP); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(rawURL), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, application/zip, */*")
	req.Header.Set("User-Agent", "Suncrow content source/1")
	resp, err := newScanContentSourceHTTPClient(allowHTTP).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("content source returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("content source document exceeds %d bytes", maxBytes)
	}
	return body, nil
}

func newScanContentSourceHTTPClient(allowHTTP bool) *http.Client {
	allowLocal := strings.EqualFold(strings.TrimSpace(os.Getenv("SUNCROW_CONTENT_SOURCE_ALLOW_LOCAL")), "1")
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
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
				if !contentSourceIPAllowed(candidate.IP, allowLocal) {
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.IP.String(), port))
				if err == nil {
					return conn, nil
				}
			}
			return nil, fmt.Errorf("content source host %q does not resolve to an allowed address", host)
		},
	}
	return &http.Client{
		Timeout:   45 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("content source stopped after 3 redirects")
			}
			return scan.ValidateContentSourceURL(req.URL.String(), allowHTTP)
		},
	}
}

func contentSourceIPAllowed(ip net.IP, allowLocal bool) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if ip.Equal(net.ParseIP("100.100.100.200")) || ip.Equal(net.ParseIP("fd00:ec2::254")) {
		return false
	}
	if ip.IsLoopback() {
		return allowLocal
	}
	return true
}
