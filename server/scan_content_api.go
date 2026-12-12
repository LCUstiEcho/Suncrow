package server

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

const (
	scanContentPackageBytes    = 16 << 20
	scanContentPackageEntries  = 500
	scanContentPackageUnpacked = 64 << 20
)

type scanContentPackageResult struct {
	Name    string           `json:"name"`
	Version string           `json:"version"`
	Kind    string           `json:"kind"`
	Created int              `json:"created"`
	Skipped int              `json:"skipped"`
	Failed  int              `json:"failed"`
	Items   []db.ScanContent `json:"items,omitempty"`
	Errors  []string         `json:"errors,omitempty"`
}

// GET /api/scan/content/catalog
func (s *Server) listScanContentCatalog(w http.ResponseWriter, _ *http.Request) {
	items := append([]scan.BuiltinContentItem(nil), scan.BuiltinContentCatalog()...)
	if s.m != nil && s.m.pg != nil {
		rules, err := s.m.pg.ListWebFingerprintRules()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if len(rules) > 0 {
			items = append(items, scan.BuiltinContentItem{
				ID: "web-fingerprints-native", Kind: "web_fingerprint",
				Name: "Native web fingerprints", Entries: int64(len(rules)),
				Version: "builtin", Source: "Suncrow", License: "Project", Default: true,
			})
		}
		packages, err := s.m.pg.ListWebFingerprintExpressionPackages()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, pack := range packages {
			items = append(items, scan.BuiltinContentItem{
				ID:        "web-fingerprints:" + pack.Source + ":" + pack.Package + "@" + pack.PackageVersion,
				Kind:      "web_fingerprint",
				Name:      pack.Package,
				Entries:   int64(pack.Count),
				Version:   pack.PackageVersion,
				Source:    pack.Source,
				SourceURL: pack.SourceURL,
				License:   pack.License,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

// GET /api/scan/content?kind=
func (s *Server) listScanContent(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind != "" && kind != "wordlist" && kind != "nuclei_template" {
		writeErr(w, http.StatusBadRequest, "kind must be wordlist or nuclei_template")
		return
	}
	items, err := store.ListScanContent(kind)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"content": items, "count": len(items)})
}

// POST /api/scan/content (multipart: kind, name, file)
func (s *Server) uploadScanContent(w http.ResponseWriter, r *http.Request) {
	// Packages are compressed archives; individual entries are still bounded by
	// MaxScanContentBytes below.
	r.Body = http.MaxBytesReader(w, r.Body, int64(scanContentPackageBytes)+(1<<20))
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error())
		return
	}
	kind := strings.TrimSpace(r.FormValue("kind"))
	name := strings.TrimSpace(r.FormValue("name"))
	packageName := strings.TrimSpace(r.FormValue("package_name"))
	packageVersion := strings.TrimSpace(r.FormValue("package_version"))
	packageLicense := strings.TrimSpace(r.FormValue("license"))
	packageSourceURL := strings.TrimSpace(r.FormValue("source_url"))
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "file is required")
		return
	}
	defer file.Close()
	filename := filepath.Base(strings.TrimSpace(header.Filename))
	isPackage := strings.EqualFold(filepath.Ext(filename), ".zip")
	readLimit := int64(scan.MaxScanContentBytes)
	if isPackage {
		readLimit = scanContentPackageBytes
	}
	body, err := io.ReadAll(io.LimitReader(file, readLimit+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if int64(len(body)) > readLimit {
		writeErr(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("file exceeds the %d byte limit", readLimit))
		return
	}
	if kind == "web_fingerprint" {
		if s.m.pg == nil {
			writeErr(w, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		result, err := importWebFingerprintPackage(s.m.pg, packageName, packageVersion, packageLicense, packageSourceURL, filename, body)
		if errors.Is(err, db.ErrWebFingerprintInvalid) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		status := http.StatusCreated
		if result.Created == 0 {
			status = http.StatusOK
		}
		writeJSON(w, status, map[string]any{"package": result})
		return
	}
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	if isPackage {
		result, err := importScanContentPackage(store, kind, packageName, packageVersion, filename, body, s.approver(r))
		if errors.Is(err, db.ErrScanContentInvalid) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		status := http.StatusCreated
		if result.Created == 0 {
			status = http.StatusOK
		}
		writeJSON(w, status, map[string]any{"package": result})
		return
	}
	if name == "" {
		name = strings.TrimSuffix(filename, filepath.Ext(filename))
	}
	if err := validateScanContent(kind, filename, body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sum := sha256.Sum256(body)
	item, err := store.CreateScanContent(kind, name, filename, hex.EncodeToString(sum[:]), body, s.approver(r))
	if errors.Is(err, db.ErrScanContentExists) {
		writeErr(w, http.StatusConflict, "a content item with this kind and name already exists")
		return
	}
	if errors.Is(err, db.ErrScanContentInUse) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if errors.Is(err, db.ErrScanContentInvalid) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"content": item})
}

// DELETE /api/scan/content/{id}
func (s *Server) deleteScanContent(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid content id")
		return
	}
	if err := store.DeleteScanContent(id); errors.Is(err, db.ErrScanContentNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	} else if errors.Is(err, db.ErrScanContentInUse) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// GET /api/scan-node/v1/content/{id}
func (s *Server) scanNodeContent(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.scanNodeFromRequest(w, r); !ok {
		return
	}
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid content id")
		return
	}
	item, body, err := store.GetScanContent(id)
	if errors.Is(err, db.ErrScanContentNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	contentType := "text/plain; charset=utf-8"
	if item.Kind == "nuclei_template" {
		contentType = "application/yaml; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Content-SHA256", item.SHA256)
	w.Header().Set("X-Content-Kind", item.Kind)
	if disposition := mime.FormatMediaType("attachment", map[string]string{"filename": item.Filename}); disposition != "" {
		w.Header().Set("Content-Disposition", disposition)
	}
	if _, err := w.Write(body); err != nil {
		return
	}
}

// scanContentPackagePlan is the pure, store-independent half of package
// import. It validates every entry and assigns the immutable content name so
// the archive rules can be unit tested without a database.
type scanContentPackagePlan struct {
	Name    string
	Version string
	Items   []scanContentPackageItem
	Failed  int
	Errors  []string
}

type scanContentPackageItem struct {
	Name     string
	Filename string
	Body     []byte
}

// importScanContentPackage expands a bounded zip archive and stores each
// supported entry as immutable scan content. The package name/version is
// carried in the content name, so re-importing the same package is idempotent
// without a schema change.
func importScanContentPackage(store *db.ScanStore, kind, packageName, packageVersion, filename string, body []byte, createdBy string) (*scanContentPackageResult, error) {
	kind = strings.TrimSpace(kind)
	if kind != "wordlist" && kind != "nuclei_template" {
		return nil, fmt.Errorf("%w: kind must be wordlist or nuclei_template", db.ErrScanContentInvalid)
	}
	plan, err := planScanContentPackage(kind, packageName, packageVersion, filename, body)
	if err != nil {
		return nil, err
	}
	result := &scanContentPackageResult{
		Name: plan.Name, Version: plan.Version, Kind: kind,
		Failed: plan.Failed, Errors: plan.Errors,
	}
	for _, item := range plan.Items {
		sum := sha256.Sum256(item.Body)
		created, err := store.CreateScanContent(kind, item.Name, item.Filename,
			hex.EncodeToString(sum[:]), item.Body, createdBy)
		if errors.Is(err, db.ErrScanContentExists) {
			result.Skipped++
			continue
		}
		if err != nil {
			result.Failed++
			result.addError(item.Name + ": " + err.Error())
			continue
		}
		result.Created++
		if len(result.Items) < 50 {
			result.Items = append(result.Items, *created)
		}
	}
	if result.Created == 0 && result.Skipped == 0 && result.Failed == 0 {
		return nil, fmt.Errorf("%w: package contains no supported %s entries", db.ErrScanContentInvalid, kind)
	}
	return result, nil
}

func planScanContentPackage(kind, packageName, packageVersion, filename string, body []byte) (*scanContentPackagePlan, error) {
	switch kind {
	case "wordlist", "nuclei_template":
	default:
		return nil, fmt.Errorf("%w: kind must be wordlist or nuclei_template", db.ErrScanContentInvalid)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, fmt.Errorf("%w: invalid zip archive: %v", db.ErrScanContentInvalid, err)
	}
	if len(zr.File) > scanContentPackageEntries {
		return nil, fmt.Errorf("%w: package has more than %d entries", db.ErrScanContentInvalid, scanContentPackageEntries)
	}
	name := scanPackageToken(packageName)
	if name == "" {
		name = scanPackageToken(strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename)))
	}
	if name == "" {
		name = "content-package"
	}
	version := scanPackageToken(packageVersion)
	if version == "" {
		version = "1"
	}
	prefix := name + "@" + version
	plan := &scanContentPackagePlan{Name: name, Version: version}
	var unpacked int64
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		entryPath := path.Clean(strings.ReplaceAll(entry.Name, "\\", "/"))
		base := path.Base(entryPath)
		if entryPath == "." || strings.HasPrefix(entryPath, "../") || path.IsAbs(entryPath) ||
			strings.HasPrefix(entryPath, "__MACOSX/") || strings.HasPrefix(base, ".") {
			continue
		}
		ext := strings.ToLower(path.Ext(base))
		if !scanContentPackageExt(kind, ext) {
			continue
		}
		if entry.UncompressedSize64 > uint64(scan.MaxScanContentBytes) {
			plan.Failed++
			plan.addError(fmt.Sprintf("%s: exceeds %d bytes", entryPath, scan.MaxScanContentBytes))
			continue
		}
		unpacked += int64(entry.UncompressedSize64)
		if unpacked > scanContentPackageUnpacked {
			return nil, fmt.Errorf("%w: package expands beyond %d bytes", db.ErrScanContentInvalid, scanContentPackageUnpacked)
		}
		rc, err := entry.Open()
		if err != nil {
			plan.Failed++
			plan.addError(entryPath + ": " + err.Error())
			continue
		}
		content, readErr := io.ReadAll(io.LimitReader(rc, int64(scan.MaxScanContentBytes)+1))
		_ = rc.Close()
		if readErr != nil {
			plan.Failed++
			plan.addError(entryPath + ": " + readErr.Error())
			continue
		}
		if len(content) > scan.MaxScanContentBytes {
			plan.Failed++
			plan.addError(fmt.Sprintf("%s: exceeds %d bytes", entryPath, scan.MaxScanContentBytes))
			continue
		}
		if err := validateScanContent(kind, base, content); err != nil {
			plan.Failed++
			plan.addError(entryPath + ": " + err.Error())
			continue
		}
		plan.Items = append(plan.Items, scanContentPackageItem{
			Name:     scanContentPackageItemName(prefix, entryPath),
			Filename: base,
			Body:     content,
		})
	}
	return plan, nil
}

func (r *scanContentPackageResult) addError(msg string) {
	if len(r.Errors) < 20 {
		r.Errors = append(r.Errors, msg)
	}
}

func (p *scanContentPackagePlan) addError(msg string) {
	if len(p.Errors) < 20 {
		p.Errors = append(p.Errors, msg)
	}
}

func scanContentPackageExt(kind, ext string) bool {
	if kind == "nuclei_template" {
		return ext == ".yaml" || ext == ".yml"
	}
	return ext == ".txt" || ext == ".lst" || ext == ".wordlist"
}

func scanPackageToken(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	var b strings.Builder
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		case r == ' ' || r == '/':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), ".-_")
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func scanContentPackageItemName(prefix, entryPath string) string {
	base := strings.TrimSuffix(entryPath, path.Ext(entryPath))
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	base = strings.Trim(b.String(), "._-")
	if base == "" {
		base = "item"
	}
	limit := 160 - len(prefix) - 1
	if limit < 8 {
		limit = 8
	}
	if len(base) > limit {
		base = base[:limit]
	}
	name := prefix + "/" + base
	if len(name) > 160 {
		name = name[:160]
	}
	return name
}

func validateScanContent(kind, filename string, body []byte) error {
	if kind != "wordlist" && kind != "nuclei_template" {
		return errors.New("kind must be wordlist or nuclei_template")
	}
	if len(body) == 0 {
		return errors.New("file is empty")
	}
	if !utf8.Valid(body) {
		return errors.New("file must be valid UTF-8 text")
	}
	if strings.IndexByte(string(body), 0) >= 0 {
		return errors.New("file must not contain NUL bytes")
	}
	ext := strings.ToLower(filepath.Ext(filename))
	switch kind {
	case "wordlist":
		if ext != ".txt" && ext != ".lst" && ext != ".wordlist" {
			return errors.New("wordlist filename must end in .txt, .lst or .wordlist")
		}
		lines := 0
		for _, line := range strings.Split(string(body), "\n") {
			if strings.TrimSpace(line) != "" {
				lines++
			}
		}
		if lines == 0 {
			return errors.New("wordlist has no entries")
		}
	case "nuclei_template":
		if ext != ".yaml" && ext != ".yml" {
			return errors.New("nuclei template filename must end in .yaml or .yml")
		}
		text := string(body)
		if !strings.Contains(text, "id:") || !strings.Contains(text, "info:") {
			return errors.New("nuclei template must contain id: and info: blocks")
		}
	}
	return nil
}
