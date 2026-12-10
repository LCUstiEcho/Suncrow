package enrich

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const rdapCacheTTL = 24 * time.Hour

type rdapCacheEntry struct {
	identities []db.AssetIdentity
	at         time.Time
}

// collectRDAP resolves domain registration facts through the public RDAP
// bootstrap. It does not touch the target: rdap.org only redirects to the
// authoritative registry, and the request carries no target-scoped headers.
// Requests are serialized to at most one per second so a backfill cannot turn
// into a registry rate-limit incident.
//
// A 404 (or 400/422 for names outside RDAP's model) means the registry has no
// registration object, which is a legitimate empty result. Every other
// failure is returned so the completion lane retries instead of caching the
// outage for a week.
func (e *Engine) collectRDAP(domain string) ([]db.AssetIdentity, error) {
	if e == nil || domain == "" {
		return nil, nil
	}
	if cached, ok := e.cachedRDAP(domain); ok {
		return cached, nil
	}
	client := e.intelClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	base := strings.TrimRight(e.rdapBase, "/")
	if base == "" {
		base = "https://rdap.org"
	}
	e.waitRDAP()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		base+"/domain/"+url.PathEscape(domain), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/rdap+json")
	req.Header.Set("User-Agent", "Suncrow asset-intel")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusBadRequest, http.StatusUnprocessableEntity:
		e.storeRDAP(domain, nil)
		return nil, nil
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("rdap %s: HTTP %d: %s", domain, resp.StatusCode, compactBody(body))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil || doc == nil {
		return nil, fmt.Errorf("rdap %s: invalid JSON", domain)
	}
	handle := rdapString(doc["handle"])
	ldhName := rdapString(doc["ldhName"])
	registrar, entities := rdapEntities(doc["entities"])
	nameservers := rdapNameservers(doc["nameservers"])
	events := rdapEvents(doc["events"])
	status := rdapStrings(doc["status"])

	data := map[string]any{
		"domain":      domain,
		"handle":      handle,
		"ldh_name":    ldhName,
		"registrar":   registrar,
		"status":      status,
		"events":      events,
		"nameservers": nameservers,
		"entities":    entities,
		"source":      "rdap",
	}
	value := firstRDAPString(handle, ldhName, registrar, domain)
	out := []db.AssetIdentity{{
		Kind:   "rdap",
		Key:    "domain",
		Value:  value,
		Data:   data,
		Source: "rdap",
	}}
	if registrar != "" {
		out = append(out, db.AssetIdentity{
			Kind:   "whois",
			Key:    "registrar",
			Value:  registrar,
			Data:   map[string]any{"domain": domain, "handle": handle, "source": "rdap"},
			Source: "rdap",
		})
	}
	e.storeRDAP(domain, out)
	return out, nil
}

// cachedRDAP serves a registration answer for 24 hours. A domain inventory
// normally has many subdomains under one registrable root; without this cache
// the lane issues one identical registry request per subdomain and trips the
// public rate limit.
func (e *Engine) cachedRDAP(domain string) ([]db.AssetIdentity, bool) {
	e.rdapCacheMu.Lock()
	defer e.rdapCacheMu.Unlock()
	entry, ok := e.rdapCache[domain]
	if !ok || time.Since(entry.at) > rdapCacheTTL {
		return nil, false
	}
	return entry.identities, true
}

func (e *Engine) storeRDAP(domain string, identities []db.AssetIdentity) {
	e.rdapCacheMu.Lock()
	defer e.rdapCacheMu.Unlock()
	if e.rdapCache == nil {
		e.rdapCache = map[string]rdapCacheEntry{}
	}
	e.rdapCache[domain] = rdapCacheEntry{identities: identities, at: time.Now()}
}

func (e *Engine) waitRDAP() {
	e.rdapMu.Lock()
	defer e.rdapMu.Unlock()
	if wait := time.Until(e.rdapNext); wait > 0 {
		time.Sleep(wait)
	}
	e.rdapNext = time.Now().Add(time.Second)
}

func rdapEntities(raw any) (string, []map[string]any) {
	arr, ok := raw.([]any)
	if !ok {
		return "", nil
	}
	registrar := ""
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		entity, ok := item.(map[string]any)
		if !ok {
			continue
		}
		roles := rdapStrings(entity["roles"])
		handle := rdapString(entity["handle"])
		name := rdapVCardName(entity["vcardArray"])
		if rdapRoleHas(roles, "registrar") && registrar == "" {
			registrar = firstRDAPString(name, handle)
		}
		if len(out) < 12 {
			out = append(out, map[string]any{
				"handle": handle,
				"name":   name,
				"roles":  roles,
			})
		}
	}
	return registrar, out
}

func rdapVCardName(raw any) string {
	arr, ok := raw.([]any)
	if !ok || len(arr) < 2 {
		return ""
	}
	props, ok := arr[1].([]any)
	if !ok {
		return ""
	}
	for _, prop := range props {
		entry, ok := prop.([]any)
		if !ok || len(entry) < 4 || rdapString(entry[0]) != "fn" {
			continue
		}
		if value := rdapString(entry[3]); value != "" {
			return value
		}
	}
	return ""
}

func rdapEvents(raw any) []map[string]any {
	arr, ok := raw.([]any)
	if !ok {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		event, ok := item.(map[string]any)
		if !ok {
			continue
		}
		action := rdapString(event["eventAction"])
		date := rdapString(event["eventDate"])
		if action == "" && date == "" {
			continue
		}
		out = append(out, map[string]any{"action": action, "date": date})
	}
	return out
}

func rdapNameservers(raw any) []string {
	arr, ok := raw.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	seen := map[string]bool{}
	for _, item := range arr {
		ns, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := strings.ToLower(strings.TrimSuffix(rdapString(ns["ldhName"]), "."))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func rdapStrings(raw any) []string {
	arr, ok := raw.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if value := rdapString(item); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func rdapString(raw any) string {
	switch value := raw.(type) {
	case string:
		return strings.TrimSpace(value)
	case json.Number:
		return value.String()
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return ""
	}
}

func firstRDAPString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func rdapRoleHas(roles []string, want string) bool {
	for _, role := range roles {
		if strings.EqualFold(role, want) {
			return true
		}
	}
	return false
}
