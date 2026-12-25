package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/intercept"
)

// assetInterceptCandidates extracts the domain/IP/URL candidate strings of an
// asset item pending insertion, for asset-interception matching. A URL's host is
// broken out and classified, so service/endpoint assets that carry "only a URL" can
// still be hit by domain/IP rules.
func assetInterceptCandidates(item assetInputItem) (domains, ips, urls []string) {
	add := func(dst *[]string, s string) {
		if s = strings.TrimSpace(s); s != "" {
			*dst = append(*dst, s)
		}
	}
	add(&domains, item.Domain)
	for _, d := range item.BoundDomains {
		add(&domains, d)
	}
	add(&ips, item.IP)
	add(&ips, item.ServiceIP)
	add(&urls, item.URL)
	if item.URL != "" {
		if u, err := url.Parse(item.URL); err == nil {
			if h := u.Hostname(); h != "" {
				// A zone-qualified IPv6 host is an IP too; net.ParseIP refuses it.
				if _, ok := db.CanonicalInterceptIP(h); ok {
					add(&ips, h)
				} else {
					add(&domains, h)
				}
			}
		}
	}
	return domains, ips, urls
}

// assetInputLabel returns a short label for an asset item pending insertion, used
// in interception explanation messages.
func assetInputLabel(item assetInputItem) string {
	typ := strings.TrimSpace(item.Type)
	var target string
	switch {
	case strings.TrimSpace(item.Domain) != "":
		target = strings.TrimSpace(item.Domain)
	case strings.TrimSpace(item.URL) != "":
		target = strings.TrimSpace(item.URL)
	case strings.TrimSpace(item.IP) != "":
		target = strings.TrimSpace(item.IP)
	case strings.TrimSpace(item.ServiceIP) != "":
		target = strings.TrimSpace(item.ServiceIP)
	default:
		target = "(unknown)"
	}
	if typ != "" {
		return fmt.Sprintf("[%s] %s", typ, target)
	}
	return target
}

// =====================================================================
// Unified asset insertion tools
// =====================================================================

// SetAssetStore wires the asset store and company store onto this ToolSet
// so the insert_assets, add_company_scope, and list_assets tools are active.
func (t *ToolSet) SetAssetStore(as *db.AssetStore, cs *db.CompanyStore) {
	t.as = as
	t.cs = cs
}

// assetInputItem is one element of the insert_assets "assets" array.
type assetInputItem struct {
	Type string `json:"type"` // root_domain|ip|subdomain|app|service|endpoint

	// ---- root_domain / subdomain ----
	Domain      string   `json:"domain"`
	ICP         string   `json:"icp"`
	RecordType  string   `json:"record_type"`
	RecordValue []string `json:"record_value"`

	// ---- ip ----
	IP           string           `json:"ip"`
	BoundDomains []string         `json:"bound_domains"`
	OpenPorts    []db.PortService `json:"open_ports"`

	// ---- app ----
	AppName     string `json:"app_name"`
	BundleID    string `json:"bundle_id"`
	Category    string `json:"category"`
	Description string `json:"description"`
	AppICP      string `json:"app_icp"`
	CompanyID   *int64 `json:"company_id"` // explicit company link (app only; others auto-attribute via scope)

	// ---- service (http) ----
	URL           string           `json:"url"`
	Technologies  []string         `json:"technologies"`
	StatusCode    *int             `json:"status_code"`
	ContentLength *int64           `json:"content_length"`
	PageTitle     string           `json:"page_title"`
	FaviconMMH3   string           `json:"favicon_mmh3"`
	FaviconURL    string           `json:"favicon_url"`
	Auth          []map[string]any `json:"auth"`
	ServiceName   string           `json:"service_name"`
	ServiceIP     string           `json:"service_ip"` // optional enrichment IP

	// ---- service (other) ----
	Port  int    `json:"port"`
	Proto string `json:"proto"`

	// ---- endpoint ----
	Method string           `json:"method"`
	Params []map[string]any `json:"params"`
}

// insertAssetsRuleLoadFailure refuses the whole insert_assets call when
// intercept rules cannot be loaded. The underlying error stays in the process
// log so the model never sees a driver string.
func insertAssetsRuleLoadFailure(err error) (actool.Result, bool) {
	if err == nil {
		return actool.Result{}, false
	}
	slog.Warn("[insert_assets] intercept rules unavailable", "err", err)
	return actool.Errorf("asset intercept rules are unavailable; insertion refused"), true
}

// triggerEnrichment hands one freshly inserted asset to the async enrichment
// engine: a domain gets a DNS resolve, an HTTP service gets a probe. Only the
// types the engine can act on are triggered — an IP, app, endpoint or non-HTTP
// service has nothing to resolve or probe on its own.
//
// The trigger is best-effort by design: the engine dedups by cooldown, drops the
// job when its queue is full, resolves DNS ungated and gates the HTTP probe on
// the target scope carried by ctx (a probe without a scope dials nothing). A nil
// engine — no manager, or a tool set built outside a worker run — is a no-op.
func (t *ToolSet) triggerEnrichment(ctx context.Context, typ string, id int64, item assetInputItem) {
	if t.enrich == nil || id <= 0 {
		return
	}
	switch typ {
	case "root_domain", "subdomain":
		if host := strings.TrimSpace(item.Domain); host != "" {
			t.enrich.ResolveDomain(id, host)
		}
	case "service":
		// Only the HTTP branch (url set) has something to probe; a non-HTTP
		// service carries no URL, so the empty check covers both.
		if raw := strings.TrimSpace(item.URL); raw != "" {
			t.enrich.ProbeSite(ctx, id, raw)
		}
	}
}

// insertAssets is the unified insert_assets agent tool.
func (t *ToolSet) insertAssets() actool.CoreTool {
	return writeTool(
		"insert_assets",
		"Register newly discovered assets in bulk; multiple types can be mixed in one call (see the type enum).\n"+
			"Required fields per type: root_domain→domain; ip→ip (must be IPv4/IPv6, not a hostname); subdomain→domain; app→app_name; service(HTTP)→url; service(non-HTTP)→service_name+port (at least one of ip/domain); endpoint→url+method. See each field's own description for the rest.\n"+
			"auth/technologies/params are append-merged, not overwritten.\n"+
			"Returns: {results:[{index,id,type}], errors:[{index,error}]}",
		obj(map[string]any{
			"company_id": intp("Optional approved company id for this batch; required when the task covers multiple approved companies and applied automatically when a single company is approved."),
			// task_id is not exposed to the model: which task a worker belongs to is
			// authoritatively assigned by the program via SetTaskID (see handler).
			"assets": map[string]any{
				"type":        "array",
				"description": "asset array; each element is one asset record",
				"items": obj(map[string]any{
					"type": map[string]any{
						"type":        "string",
						"enum":        []string{"root_domain", "ip", "subdomain", "app", "service", "endpoint"},
						"description": "asset type",
					},
					// root_domain / subdomain
					"domain":      str("root domain or subdomain (required for root_domain/subdomain)"),
					"icp":         str("ICP registration number (optional)"),
					"record_type": str("DNS record type: A/AAAA/CNAME/MX etc. (optional for subdomain)"),
					"record_value": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "list of DNS record values (optional for subdomain, e.g. [\"1.2.3.4\",\"2.3.4.5\"])",
					},
					// ip
					"ip": str("IP address — must be an IPv4/IPv6 address, not a hostname (for a hostname use the domain field of type=subdomain); required for ip type; may be filled for service/endpoint types to link the IP"),
					"bound_domains": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "list of domains bound to this IP (optional for ip type)",
					},
					"open_ports": map[string]any{
						"type":        "array",
						"description": "list of open ports (optional for ip type)",
						"items": obj(map[string]any{
							"port":    intp("port number"),
							"service": str("service name, e.g. http/ssh/mysql (optional)"),
						}, "port"),
					},
					// app
					"app_name":    str("application name (required for app type)"),
					"bundle_id":   str("Bundle ID (optional for app type)"),
					"category":    str("application category (optional)"),
					"description": str("application description (optional)"),
					"app_icp":     str("application ICP registration (optional)"),
					"company_id":  intp("owning company id (optional for app type; an app cannot be auto-attributed via scope, so specify it explicitly. The id is returned by add_company_scope)"),
					// service (http)
					"url":         str("full URL, including scheme and port (required for HTTP service; service_type is auto-set to http)"),
					"status_code": intp("HTTP response status code, e.g. 200/301/403/404 (optional)"),
					"content_length": map[string]any{
						"type":        "integer",
						"description": "HTTP response body size in bytes (optional)",
					},
					"page_title":   str("page <title> content (optional)"),
					"favicon_mmh3": str("favicon MMH3 hash (optional)"),
					"technologies": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "fingerprint/tech-stack list, e.g. [\"Nginx\",\"Vue\",\"Bootstrap\"] (optional)",
					},
					"auth": map[string]any{
						"type":        "array",
						"description": "list of discovered credentials, each with fields like type/username/password (optional, appended not overwritten)",
						"items":       map[string]any{"type": "object"},
					},
					// service (other, non-HTTP)
					"service_name": str("service name, e.g. ssh/mysql/redis (required for non-HTTP service)"),
					"port":         intp("port number (required for non-HTTP service)"),
					// endpoint
					"method": str("HTTP method: GET/POST/PUT/PATCH/DELETE etc. (required for endpoint)"),
					"params": map[string]any{
						"type":        "array",
						"description": "list of request parameters, each with location(query/body/header/path)/name/value/type (optional, appended not overwritten)",
						"items":       map[string]any{"type": "object"},
					},
				}, "type"),
			},
		}, "assets"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			if err := t.refuseInTriage("insert_assets"); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if t.as == nil {
				return actool.Errorf("insert_assets is not enabled: AssetStore is not initialized"), nil
			}
			var a struct {
				CompanyID int64            `json:"company_id"`
				Assets    []assetInputItem `json:"assets"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("invalid input: " + err.Error()), nil
			}
			// task_id is authoritatively assigned by the program (worker: SetTaskID) and
			// not accepted from the model — prevents assets going unattributed or
			// misattributed due to a missing/wrong model-supplied value. Callers without
			// a task context (auto/pentest/chat) have t.taskID=0.
			taskID := t.taskID

			type result struct {
				Index int    `json:"index"`
				ID    int64  `json:"id"`
				Type  string `json:"type"`
			}
			type errEntry struct {
				Index int    `json:"index"`
				Error string `json:"error"`
			}

			var results []result
			var errs []errEntry
			changed := false

			// Interception rules = global ∪ task-level block; allow rules = task-level allow.
			// Fail closed: a rule-load error must not evaluate as an empty set (allow all).
			blockRules, err := t.as.ListAssetInterceptRules()
			if out, refused := insertAssetsRuleLoadFailure(err); refused {
				return out, nil
			}
			var allowRules []db.AssetInterceptRule
			if t.taskID > 0 {
				tb, ta, err := t.as.TaskInterceptRulesSplit(t.taskID)
				if out, refused := insertAssetsRuleLoadFailure(err); refused {
					return out, nil
				}
				blockRules = append(blockRules, tb...)
				allowRules = ta
			}

			type batchEntry struct {
				origIndex int
				input     assetInputItem
				item      assetplane.IngestItem
			}
			var entries []batchEntry
			allowedCompanies, scopeErr := t.ingestAuthorizedCompanies(ctx)
			if scopeErr != nil {
				return actool.Errorf("insert_assets is unavailable: " + ingestErrorText(scopeErr)), nil
			}
			if a.CompanyID < 0 {
				return actool.Errorf("company_id must be a positive integer"), nil
			}
			batchCompanyID := a.CompanyID
			switch {
			case len(allowedCompanies) == 0:
				if batchCompanyID > 0 {
					return actool.Errorf("company_id is outside the authorized company scope"), nil
				}
			case batchCompanyID > 0:
				found := false
				for _, id := range allowedCompanies {
					if id == batchCompanyID {
						found = true
						break
					}
				}
				if !found {
					return actool.Errorf("company_id is outside the authorized company scope"), nil
				}
			case len(allowedCompanies) == 1:
				batchCompanyID = allowedCompanies[0]
			default:
				return actool.Errorf("company_id is required when multiple companies are approved"), nil
			}
			for i, item := range a.Assets {
				// Asset gate: intercept before allow; a rejected asset is forbidden from
				// insertion (skip the Upsert and subsequent side effects).
				domains, ips, urls := assetInterceptCandidates(item)
				if d := db.EvaluateAssetGate(blockRules, allowRules, domains, ips, urls); !d.Allowed {
					errs = append(errs, errEntry{
						Index: i,
						Error: fmt.Sprintf("asset %s %s; insertion forbidden", assetInputLabel(item), d.Reason),
					})
					continue
				}

				spec, err := insertAssetToIngestItem(item)
				if err != nil {
					errs = append(errs, errEntry{Index: i, Error: err.Error()})
					continue
				}
				if strings.TrimSpace(item.Type) == "app" && item.CompanyID != nil && *item.CompanyID > 0 {
					authorized := false
					for _, id := range allowedCompanies {
						if id == *item.CompanyID {
							authorized = true
							break
						}
					}
					if !authorized {
						errs = append(errs, errEntry{Index: i, Error: "company_id is outside the authorized company scope"})
						continue
					}
				}
				entries = append(entries, batchEntry{origIndex: i, input: item, item: spec})
			}

			if len(entries) > 0 {
				svc := t.as.AssetIngest()
				if svc == nil {
					return actool.Errorf("insert_assets is unavailable: database is not ready"), nil
				}
				items := make([]assetplane.IngestItem, len(entries))
				legacyAuth := make([][]map[string]any, len(entries))
				for i, entry := range entries {
					items[i] = entry.item
					legacyAuth[i] = entry.input.Auth
				}
				legacyKind, legacyRef := db.AssetSourceAgent, fmt.Sprintf("task:%d", taskID)
				if taskID <= 0 {
					legacyKind, legacyRef = db.AssetSourceLegacy, ""
				}
				res, err := svc.Ingest(ctx, assetplane.IngestContext{
					SourceKind:          "agent",
					SourceID:            t.ingestSourceID(),
					ActorKind:           "agent",
					ActorID:             t.ingestActorID(),
					TaskID:              taskID,
					Method:              "insert_assets",
					AllowedCompanies:    allowedCompanies,
					RestrictByCompanies: len(allowedCompanies) > 0,
					LegacyProvenance: &assetplane.LegacyProvenance{
						SourceKind: legacyKind, SourceRef: legacyRef, Engine: "",
					},
				}, assetplane.IngestBatch{
					Plane:      assetplane.PlaneExternal,
					CompanyID:  batchCompanyID,
					Mode:       assetplane.ModeObservation,
					OnError:    assetplane.OnErrorContinue,
					Items:      items,
					LegacyAuth: legacyAuth,
				})
				if err != nil {
					message := ingestErrorText(err)
					for _, entry := range entries {
						errs = append(errs, errEntry{Index: entry.origIndex, Error: message})
					}
				} else {
					for _, ir := range res.Items {
						if ir.Index < 0 || ir.Index >= len(entries) {
							continue
						}
						entry := entries[ir.Index]
						typ := strings.TrimSpace(entry.input.Type)
						if ir.Status == assetplane.StatusRejected || ir.Status == assetplane.StatusCandidate ||
							ir.Status == assetplane.StatusConflict || ir.RefID <= 0 {
							message := strings.Join(ir.Warnings, "; ")
							if message == "" {
								message = ir.Status
							}
							errs = append(errs, errEntry{
								Index: entry.origIndex,
								Error: fmt.Sprintf("asset %s %s", assetInputLabel(entry.input), message),
							})
							continue
						}
						id, err := svc.ExternalAssetIDForRef(ctx, ir.RefID)
						if err != nil || id <= 0 {
							errs = append(errs, errEntry{Index: entry.origIndex, Error: "asset could not be resolved after write"})
							continue
						}
						results = append(results, result{Index: entry.origIndex, ID: id, Type: typ})
						if !res.Replayed && !ir.Replayed {
							t.writes.Assets++
							t.anchorOwner(id)
							// Auto-completion is triggered only for an asset that was actually
							// written: a gated or failed item must not be resolved or probed.
							t.triggerEnrichment(ctx, typ, id, entry.input)
							if taskID > 0 {
								var sourceNodeID *int64
								if t.ownerNode > 0 {
									nodeID := t.ownerNode
									sourceNodeID = &nodeID
								}
								summary := "registered by the agent via insert_assets"
								if t.ownerNode > 0 {
									summary = fmt.Sprintf("registered via insert_assets by worker intent #%d", t.ownerNode)
								}
								_ = t.as.SetTaskAssetSource(taskID, id, "agent", summary, sourceNodeID)
							}
							svcIP := entry.input.ServiceIP
							if svcIP == "" {
								svcIP = entry.input.IP
							}
							_ = t.as.AddAutoScope(taskID, typ, entry.input.Domain, entry.input.URL, svcIP)
							changed = true
						}
					}
				}
			}

			if changed && t.notify != nil {
				t.notify()
			}
			return jsonResult(map[string]any{
				"results": results,
				"errors":  errs,
			})
		},
	)
}

func insertAssetToIngestItem(item assetInputItem) (assetplane.IngestItem, error) {
	typ := strings.TrimSpace(item.Type)
	spec := assetplane.IngestItem{Kind: typ}
	ids := map[string]any{}
	fields := map[string]any{}
	add := func(dst map[string]any, key, value string) {
		if value = strings.TrimSpace(value); value != "" {
			dst[key] = value
		}
	}
	switch typ {
	case "root_domain":
		add(ids, "domain", item.Domain)
		add(fields, "icp", item.ICP)
	case "subdomain":
		add(ids, "domain", item.Domain)
		add(ids, "record_type", item.RecordType)
		if len(item.RecordValue) > 0 {
			ids["record_value"] = item.RecordValue
		}
		add(fields, "icp", item.ICP)
	case "ip":
		if err := db.ValidateAssetIP(strings.TrimSpace(item.IP)); err != nil {
			return spec, err
		}
		add(ids, "ip", item.IP)
		if len(item.BoundDomains) > 0 {
			fields["bound_domains"] = item.BoundDomains
		}
		if len(item.OpenPorts) > 0 {
			ports := make([]any, 0, len(item.OpenPorts))
			for _, p := range item.OpenPorts {
				entry := map[string]any{"port": p.Port}
				if strings.TrimSpace(p.Protocol) != "" {
					entry["protocol"] = p.Protocol
				}
				if strings.TrimSpace(p.Service) != "" {
					entry["service"] = p.Service
				}
				ports = append(ports, entry)
			}
			fields["open_ports"] = ports
		}
	case "app":
		add(ids, "app_name", item.AppName)
		add(ids, "bundle_id", item.BundleID)
		add(fields, "category", item.Category)
		add(fields, "description", item.Description)
		add(fields, "app_icp", item.AppICP)
		if item.CompanyID != nil && *item.CompanyID > 0 {
			fields["company_id"] = *item.CompanyID
		}
	case "service":
		if strings.TrimSpace(item.URL) != "" {
			add(ids, "url", item.URL)
			svcIP := strings.TrimSpace(item.ServiceIP)
			if svcIP == "" {
				svcIP = strings.TrimSpace(item.IP)
			}
			add(ids, "ip", svcIP)
			if len(item.Technologies) > 0 {
				fields["technologies"] = item.Technologies
			}
			if item.StatusCode != nil {
				fields["status_code"] = *item.StatusCode
			}
			if item.ContentLength != nil {
				fields["content_length"] = *item.ContentLength
			}
			add(fields, "page_title", item.PageTitle)
			add(fields, "favicon_mmh3", item.FaviconMMH3)
			add(fields, "favicon_url", item.FaviconURL)
		} else {
			add(ids, "domain", item.Domain)
			add(ids, "ip", item.IP)
			if item.Port > 0 {
				ids["port"] = item.Port
			}
			add(ids, "service_name", item.ServiceName)
		}
	case "endpoint":
		add(ids, "url", item.URL)
		add(ids, "method", item.Method)
		add(ids, "ip", item.ServiceIP)
		if len(item.Params) > 0 {
			params := make([]any, 0, len(item.Params))
			for _, p := range item.Params {
				params = append(params, p)
			}
			fields["params"] = params
		}
	default:
		return spec, fmt.Errorf("unknown type: %s", typ)
	}
	spec.Identifiers = ids
	spec.Fields = fields
	return spec, nil
}

// addCompanyScope writes to company_scope table and triggers asset attribution.
func (t *ToolSet) addCompanyScope() actool.CoreTool {
	return writeTool(
		"add_company_scope",
		"Add domains/IPs/CIDRs/ICP registrations/company keywords to a company's [asset scope] — domains, networks, and ICPs automatically claim matching assets; keywords are only provided to the agent as scope hints.\n"+
			"Company names are unique: if the company doesn't exist it is created; if it exists it is reused (the scope is just merged in).\n"+
			"scope is one entry per line; the system auto-recognizes: root domain / URL / single IP / CIDR range / ICP registration / company keyword.\n"+
			"Always give reason explaining the attribution basis (whois/certificates/ASN etc.).\n"+
			"Guardrails: bare TLDs and overly wide ranges are rejected (IPv4 prefixes must be /16-/32, IPv6 prefixes /32-/128); invalid lines are skipped and reported in errors.\n"+
			"Global write: the company list and every task share this data. The platform manager (auto) applies the change directly. Any other agent must use two steps: first call without confirm_token is a read-only dry-run that reports the impact and returns a short-lived confirm_token; the second call with the same arguments plus that confirm_token waits for operator approval before writing.\n"+
			"Rules written by an agent are always stored unapproved (approved_by_operator=false): they never enter task_scope_egress and do not change asset attribution until an operator approves them in the Companies page.",
		obj(map[string]any{
			"company":       str("company name (created if absent, reused if present; names are unique)"),
			"scope":         str("asset scope, one entry per line: domain / URL / IP / CIDR / ICP registration / company keyword"),
			"reason":        str("attribution basis (evidence/source); required"),
			"logo":          str("company logo URL (optional; only effective when creating a new company)"),
			"confirm_token": str("Optional. Auto applies directly without it. Any other agent: omit for a read-only dry-run, then pass the token returned by the dry-run to apply the exact previewed change (that call waits for operator approval). Never invent or reuse a token."),
		}, "company", "scope"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			if err := t.refuseInTriage("add_company_scope"); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if t.cs == nil {
				return actool.Errorf("add_company_scope is not enabled: CompanyStore is not initialized"), nil
			}
			var a struct {
				Company      string `json:"company"`
				Scope        string `json:"scope"`
				Reason       string `json:"reason"`
				Logo         string `json:"logo"`
				ConfirmToken string `json:"confirm_token"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			company := strings.TrimSpace(a.Company)
			if company == "" {
				return actool.Errorf("company must not be empty"), nil
			}
			ri := RunInfoFrom(ctx)
			token := strings.TrimSpace(a.ConfirmToken)
			lines := splitLines(a.Scope)
			// Auto is the platform manager: its company management keeps working
			// in one step. Every other agent must dry-run and then confirm under
			// operator approval (§5.27).
			if ri.AgentKey == "auto" && token == "" {
				companyID, _, err := t.cs.UpsertCompany(company, a.Logo)
				if err != nil {
					return actool.Errorf("failed to create/get company: " + err.Error()), nil
				}
				// Agent-written rules are stored unapproved: they never enter a
				// task's sandbox egress or scope-derived attribution.
				added, skipped, invalid, errMsgs := t.cs.AddScope(companyID, lines, a.Reason, false)
				out := map[string]any{
					"company_id": companyID,
					"added":      added,
					"skipped":    skipped,
					"invalid":    invalid,
				}
				if len(errMsgs) > 0 {
					out["errors"] = errMsgs
				}
				return jsonResult(out)
			}
			inputs := make([]db.ScopeInput, 0, len(lines))
			for _, line := range lines {
				inputs = append(inputs, db.ScopeInput{Value: line})
			}
			actor := companyScopeActorKey(ctx)
			if token == "" {
				pv, err := t.cs.PreviewScopeWrite(company, a.Logo, inputs)
				if err != nil {
					return actool.Errorf("dry-run failed: " + err.Error()), nil
				}
				out := map[string]any{
					"dry_run":                 true,
					"company":                 pv.CompanyName,
					"company_exists":          pv.CompanyExists,
					"company_will_be_created": pv.CompanyWillBeCreated,
					"name_will_change":        pv.NameWillChange,
					"logo_will_change":        pv.LogoWillChange,
					"rules":                   pv.Rules,
					"will_add":                pv.WillAdd,
					"will_skip":               pv.WillSkip,
					"invalid":                 pv.Invalid,
					"existing_rules":          pv.ExistingRules,
					"assets_in_company":       pv.AssetsInCompany,
					"approved_by_operator":    false,
					"egress_impact":           "none: rules are stored unapproved (approved_by_operator=false) and never enter task_scope_egress or scope-derived asset attribution until an operator approves them",
					"confirm_token":           issueCompanyScopeConfirm(actor, companyScopeBindingDigest(pv.Digest, a.Reason)),
					"expires_in_seconds":      int(companyScopeConfirmTTL / time.Second),
					"next":                    "No changes were made. To apply this exact change, call add_company_scope again with the same company, scope, reason, logo and this confirm_token. That call waits for operator approval.",
				}
				if pv.CompanyID > 0 {
					out["company_id"] = pv.CompanyID
				}
				if pv.PreviousName != "" && pv.NameWillChange {
					out["previous_name"] = pv.PreviousName
				}
				if len(pv.ValidationErrors) > 0 {
					out["errors"] = pv.ValidationErrors
				}
				return jsonResult(out)
			}
			rec, ok := takeCompanyScopeConfirm(token, actor)
			if !ok {
				return actool.Errorf("invalid or expired confirm_token for this run: nothing was changed. Run the dry-run again (call add_company_scope without confirm_token) and confirm the new impact."), nil
			}
			pv, err := t.cs.PreviewScopeWrite(company, a.Logo, inputs)
			if err != nil {
				return actool.Errorf("confirm precheck failed: " + err.Error()), nil
			}
			if companyScopeBindingDigest(pv.Digest, a.Reason) != rec.digest {
				return actool.Errorf("the company or its scope changed since the dry-run: nothing was changed. Run the dry-run again and confirm the new impact."), nil
			}
			actorID := ri.AgentKey
			if actorID == "" {
				actorID = t.worker
			}
			if actorID == "" {
				actorID = "agent"
			}
			res, err := t.cs.ApplyAgentScopeProposal(company, a.Logo, inputs, a.Reason, db.CompanyScopeWriteAudit{
				ActorType:      "agent",
				ActorID:        actorID,
				TaskID:         ri.TaskID,
				ConversationID: intercept.ConvIDFromContext(ctx),
			})
			if err != nil {
				return actool.Errorf("failed to apply company scope: " + err.Error()), nil
			}
			out := map[string]any{
				"company_id":           res.CompanyID,
				"company":              company,
				"company_created":      res.CompanyCreated,
				"added":                res.Added,
				"skipped":              res.Skipped,
				"invalid":              res.Invalid,
				"approved_by_operator": false,
				"audit":                "recorded",
				"egress_impact":        "none",
			}
			if res.Renamed {
				out["renamed"] = true
			}
			if len(res.Errors) > 0 {
				out["errors"] = res.Errors
			}
			return jsonResult(out)
		},
	)
}

// taskScopeLabel is the honest description of task_scope while the RoE is not back:
// it drives coverage and asset filters, and nothing enforces it on tool calls.
const taskScopeLabel = "coverage scope, not enforced"

// addTaskScope lets the plan agent add test scope to THE CURRENT TASK — the coverage
// denominator (coverage scope, not enforced). Worker discoveries are auto-scoped
// (precise host) by insertAssets; this tool is for DELIBERATELY WIDENING: pull a whole
// root domain or whole company into scope, or add a specific subdomain / ip.
func (t *ToolSet) addTaskScope() actool.CoreTool {
	return writeTool(
		"add_task_scope",
		"Add test scope to [this task] — "+taskScopeLabel+": it is the denominator of asset test coverage; nothing blocks a tool call outside it.\n"+
			"Supported kinds: company (all assets under the company) / root_domain (a whole root domain, including all subdomains) / subdomain (a single precise subdomain) / ip / cidr / icp / keyword.\n"+
			"Note: hosts a worker touches one by one are [automatically] added to the scope by the system (precise subdomains), but they count toward coverage and list_untested_assets only under a declared domain or IP root (a root_domain/subdomain/ip/cidr goal target or scope added here or manually; a company/icp/keyword entry is not such a root); this tool is for [deliberate widening] — pulling in a whole root domain / whole company, or adding a specific subdomain/IP.\n"+
			"Operator approval in Task Scope is required before these rows grant sandbox egress; until then they are coverage-only.\n"+
			"value: for company pass the company name or id (the company must already exist); for root_domain/subdomain pass a domain; for ip/cidr pass an IP or range; for icp/keyword pass an ICP number or company keyword.\n"+
			"Always give reason explaining the basis (auditable). Use the entries array for multiple entries.",
		obj(map[string]any{
			"entries": map[string]any{"type": "array", "description": "batch: [{kind, value}]. kind ∈ company/root_domain/subdomain/ip/cidr/icp/keyword.", "items": map[string]any{"type": "object"}},
			"kind":    str("[single] company / root_domain / subdomain / ip / cidr / icp / keyword"),
			"value":   str("[single] company name or id / domain / IP / CIDR / ICP / keyword"),
			"reason":  str("basis for adding (for audit); required"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if err := t.refuseInTriage("add_task_scope"); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if t.as == nil {
				return actool.Errorf("add_task_scope is not enabled: AssetStore is not initialized"), nil
			}
			if t.taskID <= 0 {
				return actool.Errorf("add_task_scope requires a task context (no current task)"), nil
			}
			type scopeEntry struct {
				Kind  string `json:"kind"`
				Value string `json:"value"`
			}
			var a struct {
				Entries    []scopeEntry `json:"entries"`
				scopeEntry              // single mode
				Reason     string       `json:"reason"`
			}
			_ = json.Unmarshal(in, &a)
			items := a.Entries
			if len(items) == 0 {
				items = []scopeEntry{a.scopeEntry}
			}
			var added []map[string]any
			errs := map[string]string{}
			for i, e := range items {
				ts, err := t.as.AddAgentScope(t.taskID, strings.TrimSpace(e.Kind), e.Value, a.Reason, "agent")
				if err != nil {
					errs[strconv.Itoa(i)] = err.Error()
					continue
				}
				added = append(added, map[string]any{
					"kind": ts.Kind, "domain": ts.Domain, "net": ts.Net, "value": ts.Value,
					"company_id": ts.CompanyID, "source": ts.Source, "reason": ts.Reason, "expanded": ts.Expanded,
					"approved_by_operator": ts.ApprovedByOperator,
				})
			}
			out := map[string]any{"added": added}
			if len(added) > 0 {
				out["note"] = "Agent-added scope is coverage-only until an operator approves it in Task Scope; it does not grant sandbox egress."
			}
			if len(errs) > 0 {
				out["errors"] = errs
			}
			return jsonResult(out)
		},
	)
}

// listUntestedAssets lets the plan agent pull the current + directly inherited
// scope's not-yet-tested assets on demand (filter by type, paginated).
func (t *ToolSet) listUntestedAssets() actool.CoreTool {
	return readTool(
		"list_untested_assets",
		"Query the assets inside the scope of [this task and directly related tasks] that haven't been covered by fact anchors yet (related scopes are read-only; it informs your own judgment about supplementary testing — it doesn't decide for you).\n"+
			"Optional filter by asset type: root_domain/subdomain/service/app/endpoint/ip.\n"+
			"Pagination: page starts at 1, page_size defaults to 10. Returns {assets:[{id,type,label}], total, page, page_size}. Only available in a task context.",
		obj(map[string]any{
			"type":      str("asset type filter (optional): root_domain/subdomain/service/app/endpoint/ip"),
			"page":      intp("page number, starting at 1 (default 1)"),
			"page_size": intp("entries per page (default 10, max 100)"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.as == nil {
				return actool.Errorf("list_untested_assets is not enabled: AssetStore is not initialized"), nil
			}
			if t.taskID <= 0 || t.ts == nil {
				return actool.Errorf("list_untested_assets requires a task context"), nil
			}
			var a struct {
				Type     string `json:"type"`
				Page     int    `json:"page"`
				PageSize int    `json:"page_size"`
			}
			_ = json.Unmarshal(in, &a)
			a.Page = clampToolPage(a.Page)
			a.PageSize = clampToolLimit(a.PageSize, 10)
			offset := (a.Page - 1) * a.PageSize
			assets, total, err := t.as.ListUntestedAssetsWithSources(t.taskID, strings.TrimSpace(a.Type), a.PageSize, offset)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(map[string]any{
				"assets": assets, "total": total, "page": a.Page, "page_size": a.PageSize,
			})
		},
	)
}

// listAssets lets an agent query the asset table.
func (t *ToolSet) listAssets() actool.CoreTool {
	return readTool(
		"list_assets",
		"Query the asset library: search by DSL expression, or fetch directly by id/ids; supports pagination. Only returns assets inside the test scope of [this task and directly related tasks].\n"+
			"DSL: field=value fuzzy (ILIKE) | field==value exact | field!=value exclusion | numeric fields support > >= < <= | a bare word = full-text fuzzy; combine with AND/OR (AND binds tighter), parentheses for grouping. The asset type uses the separate type parameter, not the DSL.\n"+
			"When neither id nor ids is passed, dsl must be non-empty (no unconditional full-table queries).\n"+
			"Available fields: domain (root/sub/service domain), root_domain, ip, url, page_title, icp, service_name, app_name, method (e.g. GET/POST), service_type (http|other), record_type (e.g. A/CNAME), technology (array, =fuzzy ==exact), port/status_code/company_id (integer).\n"+
			"Examples: status_code>=400 AND technology=shiro ; (port==80 OR port==443) AND technology=nginx",
		obj(map[string]any{
			"dsl":           str(`DSL query expression (syntax/fields in the tool description). Must be non-empty when id/ids are not passed.`),
			"type":          str("asset type filter: root_domain|ip|subdomain|app|service|endpoint (a separate field, stackable with dsl; type alone is not enough for a query — dsl is still required)"),
			"id":            intp("fetch directly by a single asset id (optional, mutually exclusive with dsl/type)"),
			"ids":           map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "fetch directly by multiple asset ids (optional, mutually exclusive with dsl/type)"},
			"limit":         intp("return cap, default 10, max 100 (optional)"),
			"offset":        intp("pagination offset, default 0 (optional)"),
			"sort":          str("Optional DSL-query sort: last_seen, created_at, updated_at or priority."),
			"order":         str("Optional sort direction: asc or desc. priority only supports desc."),
			"priority_band": str("Optional DSL-query priority filter: critical, high, normal, low or insufficient_data."),
			"scored":        map[string]any{"type": "boolean", "description": "Optional DSL-query filter for scored or unscored assets."},
			"freshness":     str("Optional DSL-query freshness filter: active, aging or stale."),
			"tag":           str("Optional DSL-query tag filter."),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.as == nil {
				return actool.Errorf("list_assets is not enabled: AssetStore is not initialized"), nil
			}
			var a struct {
				DSL          string  `json:"dsl"`
				Type         string  `json:"type"`
				ID           int64   `json:"id"`
				IDs          []int64 `json:"ids"`
				Limit        int     `json:"limit"`
				Offset       int     `json:"offset"`
				Sort         string  `json:"sort"`
				Order        string  `json:"order"`
				PriorityBand string  `json:"priority_band"`
				Scored       *bool   `json:"scored"`
				Freshness    string  `json:"freshness"`
				Tag          string  `json:"tag"`
			}
			_ = json.Unmarshal(in, &a)
			a.Limit = clampToolLimit(a.Limit, 10)
			a.Offset = clampToolOffset(a.Offset)
			normalized, err := db.NormalizeAssetListQuery(db.AssetListQueryParams{
				Sort:         a.Sort,
				Order:        a.Order,
				PriorityBand: a.PriorityBand,
				Scored:       a.Scored,
				Freshness:    a.Freshness,
				Tag:          a.Tag,
			})
			if err != nil {
				prefix := "filter error: "
				if msg := err.Error(); msg == "invalid_sort" || msg == "invalid_order" {
					prefix = "sort error: "
				}
				return actool.Errorf(prefix + err.Error()), nil
			}
			sort, filter := normalized.Sort, normalized.Filter

			var assets []*db.Asset
			switch {
			case a.ID > 0:
				assets, err = t.as.GetByIDsInScope(t.taskID, []int64{a.ID})
			case len(a.IDs) > 0:
				assets, err = t.as.GetByIDsInScope(t.taskID, a.IDs)
			case a.DSL != "":
				assets, err = t.as.QueryDSLInScopeSorted(a.DSL, a.Type, t.taskID, a.Limit, a.Offset, sort, filter)
			default:
				return actool.Errorf("dsl must not be empty when id/ids are not passed: unconditional queries over all assets are not allowed; please provide query conditions"), nil
			}
			if err != nil {
				return actool.Errorf("DSL error: " + err.Error()), nil
			}
			return jsonResult(map[string]any{
				"count":  len(assets),
				"assets": assets,
			})
		},
	)
}

// getAssetContext returns the complete structured collection context for one or
// more assets. list_assets is the search/index view; this tool is the deep read
// used before planning a test: DNS, certificates, HTTP details, services,
// ASN/RDAP identities, relationships, provenance and missing collection lanes.
func (t *ToolSet) getAssetContext() actool.CoreTool {
	return readTool(
		"get_asset_context",
		"Read the deep collection context of assets in this task's scope. Use it after list_assets finds a target: it returns DNS records, certificates, the latest HTTP headers/redirect/TLS detail, port-level service banners, ASN/RDAP identities, relationships and provenance, plus a gaps list showing what has not been collected yet. Prefer one id when planning a focused test; ids/dsl are for bounded batches.",
		obj(map[string]any{
			"id":    intp("asset id (optional, mutually exclusive with ids/dsl)"),
			"ids":   map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "asset ids (optional, mutually exclusive with id/dsl)"},
			"dsl":   str("DSL query used to select assets when id/ids are not passed (same syntax as list_assets)"),
			"limit": intp("maximum assets to return, default 5, max 20 (optional)"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.as == nil {
				return actool.Errorf("get_asset_context is not enabled: AssetStore is not initialized"), nil
			}
			var a struct {
				ID    int64   `json:"id"`
				IDs   []int64 `json:"ids"`
				DSL   string  `json:"dsl"`
				Limit int     `json:"limit"`
			}
			_ = json.Unmarshal(in, &a)
			a.Limit = clampToolLimit(a.Limit, 5)
			if a.Limit > 20 {
				a.Limit = 20
			}
			var assets []*db.Asset
			var err error
			switch {
			case a.ID > 0:
				assets, err = t.as.GetByIDsInScope(t.taskID, []int64{a.ID})
			case len(a.IDs) > 0:
				assets, err = t.as.GetByIDsInScope(t.taskID, a.IDs)
			case strings.TrimSpace(a.DSL) != "":
				assets, err = t.as.QueryDSLInScope(a.DSL, "", t.taskID, a.Limit, 0)
			default:
				return actool.Errorf("id, ids or dsl is required"), nil
			}
			if err != nil {
				return actool.Errorf("asset query: " + err.Error()), nil
			}
			if len(assets) > a.Limit {
				assets = assets[:a.Limit]
			}
			type contextItem struct {
				Asset      *db.Asset            `json:"asset"`
				Collection *db.AssetCollection  `json:"collection"`
				Provenance []db.AssetProvenance `json:"provenance"`
				Gaps       []string             `json:"gaps"`
			}
			items := make([]contextItem, 0, len(assets))
			for _, asset := range assets {
				collection, err := t.as.GetAssetCollection(asset.ID)
				if err != nil {
					return actool.Errorf("load asset collection: " + err.Error()), nil
				}
				provenance, err := t.as.ListAssetProvenance(asset.ID)
				if err != nil {
					return actool.Errorf("load asset provenance: " + err.Error()), nil
				}
				items = append(items, contextItem{
					Asset:      asset,
					Collection: collection,
					Provenance: provenance,
					Gaps:       assetCollectionGaps(asset, collection),
				})
			}
			return jsonResult(map[string]any{"count": len(items), "assets": items})
		},
	)
}

func assetCollectionGaps(asset *db.Asset, collection *db.AssetCollection) []string {
	gaps := make([]string, 0, 4)
	if collection == nil {
		return []string{"collection"}
	}
	if len(collection.DNS) == 0 {
		gaps = append(gaps, "dns")
	}
	if collection.HTTP == nil && strings.TrimSpace(asset.URL) != "" {
		gaps = append(gaps, "http")
	}
	if len(collection.Certificates) == 0 && strings.HasPrefix(strings.ToLower(asset.URL), "https://") {
		gaps = append(gaps, "certificate")
	}
	hasIdentity := func(kind string) bool {
		for _, identity := range collection.Identities {
			if identity.Kind == kind {
				return true
			}
		}
		return false
	}
	if strings.TrimSpace(asset.IP) != "" && !hasIdentity("asn") {
		gaps = append(gaps, "asn")
	}
	if (asset.Type == "root_domain" || asset.Type == "subdomain") &&
		strings.TrimSpace(asset.Domain) != "" && !hasIdentity("rdap") {
		gaps = append(gaps, "rdap")
	}
	if asset.Port != nil && len(collection.Services) == 0 {
		gaps = append(gaps, "services")
	}
	return gaps
}

// listCompanies lets an agent enumerate companies with their scope + asset count.
func (t *ToolSet) listCompanies() actool.CoreTool {
	return readTool(
		"list_companies",
		"List the [companies] in the asset library with their asset scopes (scope) and attributed asset counts. Used to see which companies exist and "+
			"to get a company_id (used when insert_assets links an app, or when list_assets filters by company_id)."+
			"The optional search fuzzy-filters by company name (case-insensitive); empty returns all.",
		obj(map[string]any{
			"search": str("fuzzy filter by company name (optional, case-insensitive); empty returns all"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.cs == nil {
				return actool.Errorf("list_companies is not enabled: CompanyStore is not initialized"), nil
			}
			var a struct {
				Search string `json:"search"`
			}
			_ = json.Unmarshal(in, &a)
			cos, err := t.cs.ListCompanies()
			if err != nil {
				return actool.Errorf("failed to query companies: " + err.Error()), nil
			}
			q := strings.ToLower(strings.TrimSpace(a.Search))
			type companyOut struct {
				ID         int64    `json:"id"`
				Name       string   `json:"name"`
				AssetCount int      `json:"asset_count"`
				Scope      []string `json:"scope"`
			}
			out := make([]companyOut, 0, len(cos))
			for _, c := range cos {
				if q != "" && !strings.Contains(strings.ToLower(c.Name), q) {
					continue
				}
				scope := make([]string, 0, len(c.Scope))
				for _, r := range c.Scope {
					scope = append(scope, r.Raw)
				}
				out = append(out, companyOut{ID: c.ID, Name: c.Name, AssetCount: c.AssetCount, Scope: scope})
			}
			return jsonResult(map[string]any{"count": len(out), "companies": out})
		},
	)
}

// splitLines splits a multi-line string into non-empty trimmed lines.
func splitLines(s string) []string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// WorkerTools returns the tool set for a work agent.
func (t *ToolSet) WorkerTools() []actool.CoreTool {
	tools := []actool.CoreTool{
		t.getIntentContext(),
		// list_findings stays: check the task's confirmed findings before reporting, to
		// avoid reporting the same finding twice.
		t.listFindings(),
		t.addFinding(), t.recordFact(),
		// coverage ledger (coverage-only: dropped when coverage_enabled=false).
		t.recordCoverage(),
		// asset management (handlers guard nil store internally).
		// add_company_scope is not given to workers: defining a company's asset scope is
		// the duty of planning/main-control/Auto; a worker only executes exploration.
		t.insertAssets(), t.listAssets(), t.getAssetContext(),
		t.ingestAssetObservations(),
		t.getAssetPlaneOverview(), t.searchAssetPlane(), t.getAssetPlaneItem(),
		// bbot output by path: in-scope assets via insert_assets, the rest as
		// third_party_intel facts (never auto-scoped).
		t.ingestBbot(),
		// scanner output (nmap -oX) by path, without the raw output.
		t.ingestScanOutput(),
		// Task credentials (#3): reuse user-declared test accounts, record
		// self-registered ones so they are not forgotten.
		t.saveTaskCredential(), t.listTaskCredentials(),
		// Ghidra static analysis (optional sidecar; SUNCROW_GHIDRA_URL). The tools
		// report "not configured" instead of failing when the service is absent.
		t.ghidraStatus(), t.ghidraAnalyze(), t.ghidraJob(), t.ghidraFunctions(),
		t.ghidraDecompile(), t.ghidraStrings(), t.ghidraAttackSurface(),
		// Cross-work review: a worker can also reuse other works' observations to avoid
		// duplicate work.
		// search_all_worker_traces: no need to know an intent_id first — fish out matching
		// steps globally by keyword;
		// get_worker_trace: once a work is locked, list steps / search in place / fetch
		// full content.
		t.searchAllWorkerTraces(), t.getWorkerTrace(),
		// node_detail: once a worker has an intent_id/node id, it can look up that node's
		// full detail (pairs with the review above).
		t.nodeDetail(),
		// knowledge_lookup: cite a stable ATT&CK/WSTG/CWE id when reporting a
		// finding or a fact, or look up a test while executing an intent.
		t.knowledgeLookup(),
		// lease_status: check live per-host mutation leases before hitting lease conflicts.
		t.leaseStatus(),
		t.waitForLease(),
		t.taskBriefTool(),
		// The following tools are still [not given] to workers, reserved for
		// planner/main (reading context, cross-work retrospection are planning duties; a
		// worker only executes and writes back its single intent):
		// list_facts / list_companies / list_worker_traces.
	}
	// Workers only read finding cases; creating/merging/reviewing cases is a
	// planner/main-agent triage duty.
	return append(tools, t.findingCaseReadTools()...)
}

// MainAgentTools returns the human-interface tool set.
func (t *ToolSet) MainAgentTools() []actool.CoreTool {
	tools := []actool.CoreTool{
		t.graphOverview(), t.listFindings(), t.listFacts(), t.nodeDetail(),
		t.expandDigest(), // cold-digest §6.1
		t.getWorkerOutput(), t.getWorkerTrace(), t.searchAllWorkerTraces(), t.addHint(), t.addIntent(),
		// steer_work: the human can inject a course-correction instruction into a running
		// intent (work) in real time (no interruption, no lost progress).
		t.steerWorkTool(),
		// set_goals: the human can add a new final goal to this task at runtime (the
		// planner re-judges completion accordingly).
		t.setGoals(),
		// set_constraints: the human can add/modify operation constraints (allow/deny) at
		// runtime, bounding the planner/workers' exploration.
		t.setConstraints(),
		// asset management (handlers guard nil store internally)
		// add_company_scope is a global company-scope write, not a task action: it is
		// default-bound only to auto (platform management).
		t.insertAssets(), t.listAssets(), t.getAssetContext(),
		t.ingestAssetObservations(),
		t.getAssetPlaneOverview(), t.searchAssetPlane(), t.getAssetPlaneItem(),
		// one-shot native scans from the human-facing chat; schedules remain
		// operator-only tools in the web console/API.
		t.createScanJobTool(), t.getScanStatusTool(), t.listScanResultsTool(), t.listScanProfilesTool(),
		t.addFinding(), t.recordFact(),
		t.addTaskScope(),
		// list_untested_assets: query untested assets in this task's scope on demand
		// (by type + paginated), and decide on supplementary testing yourself.
		t.listUntestedAssets(),
	}
	return append(tools, t.FindingCaseTools()...)
}

// AllDomainTools returns the union of all domain tools across all agent types,
// deduped by name (mainagent order wins). Used by the server to build a registry
// for injecting domain tools into agents (Auto, custom) that don't own a per-task
// ToolSet. The caller provides real stores; tools are callable at taskID=0 scope.
func (t *ToolSet) AllDomainTools() []actool.CoreTool {
	seen := map[string]bool{}
	var out []actool.CoreTool
	all := append(append(t.MainAgentTools(), t.PlannerTools()...), t.WorkerTools()...)
	// add_company_scope is a platform-level company scope write (it may create the
	// company and re-attributes assets for every task), so no task role carries it
	// in its per-role set any more: it is default-bound to auto only. It stays in
	// the server registry so Auto — whose base is empty — still receives it when
	// its tools row binds it.
	all = append(all, t.addCompanyScope())
	for _, tool := range all {
		if !seen[tool.Name()] {
			seen[tool.Name()] = true
			out = append(out, tool)
		}
	}
	return out
}
