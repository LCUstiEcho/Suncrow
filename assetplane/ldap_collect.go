package assetplane

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

type adCollectTarget struct {
	URL           string
	BaseDN        string
	FQDN          string
	Client        *ldapClient
	Paging        bool
	Primary       bool
	GlobalCatalog bool
}

func sameLDAPURL(left, right string) bool {
	return strings.EqualFold(strings.TrimRight(strings.TrimSpace(left), "/"), strings.TrimRight(strings.TrimSpace(right), "/"))
}

func normalizeADFQDN(value string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(value), "."))
}

func longestMatchingADDomain(host string, domains map[string]bool) string {
	host = normalizeADFQDN(host)
	if host == "" {
		return ""
	}
	best := ""
	for domain := range domains {
		domain = normalizeADFQDN(domain)
		if domain == "" {
			continue
		}
		if host == domain || strings.HasSuffix(host, "."+domain) {
			if len(domain) > len(best) {
				best = domain
			}
		}
	}
	return best
}

// ADCS is forest-level configuration. Certificate templates live at the
// forest configuration partition, while a CA is usually operated by a domain
// joined server. Attribute each object to an evidence-backed domain instead of
// blindly assigning the whole forest to whichever DC happened to be queried.
func assignADCSDomains(authorities []ADCSAuthority, templates []ADCSTemplate, domains map[string]bool, forestRoot, primary string) {
	forestRoot = normalizeADFQDN(forestRoot)
	primary = normalizeADFQDN(primary)
	templateDomain := forestRoot
	if templateDomain == "" || !domains[templateDomain] {
		templateDomain = primary
	}
	for i := range templates {
		templates[i].DomainFQDN = templateDomain
	}
	for i := range authorities {
		domain := longestMatchingADDomain(authorities[i].DNSHostName, domains)
		if domain == "" {
			domain = templateDomain
		}
		authorities[i].DomainFQDN = domain
	}
}

// CollectAD collects the primary domain plus any configured extra domains
// (or the whole forest through Global Catalog). Each domain is attributed on
// the returned objects so ApplyADSnapshot can keep multi-domain data separate.
// Any partial domain failure marks Complete=false, which prevents the apply
// step from stale-marking objects that were simply not reached in this run.
func CollectAD(ctx context.Context, src SourceRuntime, full bool) (*ADSnapshot, error) {
	started := time.Now().UTC()
	client, opts, dse, err := connectAD(ctx, src)
	if err != nil {
		return nil, err
	}
	defer client.close()
	paging := supportsPaging(dse)
	baseDN := strings.TrimSpace(opts.BaseDN)
	if baseDN == "" {
		baseDN = dse.first("defaultNamingContext")
	}
	if baseDN == "" {
		return nil, errors.New("AD server did not expose defaultNamingContext; set config.base_dn")
	}
	forestRootDN := dse.first("rootDomainNamingContext")
	if forestRootDN == "" {
		forestRootDN = baseDN
	}
	configDN := dse.first("configurationNamingContext")
	domainFQDN := dnToFQDN(baseDN)
	forestRoot := dnToFQDN(forestRootDN)
	if forestRoot == "" {
		forestRoot = domainFQDN
	}
	if domainFQDN == "" {
		return nil, errors.New("could not derive domain FQDN from base_dn")
	}

	snapshot := &ADSnapshot{
		Full:            full,
		Complete:        true,
		StartedAt:       started,
		Domains:         make([]ADDomain, 0, 6),
		Computers:       make([]ADComputer, 0, 128),
		Users:           make([]ADUser, 0, 128),
		Groups:          make([]ADGroup, 0, 64),
		ACLs:            make([]ADACLEntry, 0),
		ADCSAuthorities: make([]ADCSAuthority, 0),
		ADCSTemplates:   make([]ADCSTemplate, 0),
		OUs:             make([]ADOU, 0),
		GPOs:            make([]ADGPO, 0),
		Capabilities:    make([]CapabilityResult, 0, 5),
	}
	warnings := make([]string, 0)
	markIncomplete := func(message string) {
		message = strings.TrimSpace(message)
		if message == "" {
			return
		}
		snapshot.Complete = false
		if len(warnings) < 64 {
			warnings = append(warnings, message)
		}
	}

	domainEntries, err := client.search(ctx, baseDN, 0, filterPresent("objectClass"), []string{
		"name", "objectGUID", "objectSid", "dnsHostName",
	}, false, paging)
	if err != nil {
		return nil, fmt.Errorf("AD domain lookup: %w", err)
	}
	if len(domainEntries) == 0 {
		return nil, errors.New("AD domain object not found at base_dn")
	}
	domainEntry := domainEntries[0]
	domainSID := parseSID(domainEntry.first("objectSid"))
	netbios := domainNetBIOS(ctx, client, configDN, baseDN, paging)
	forestWarnings := make([]string, 0, 2)
	forestEntry := &domainEntry
	if !strings.EqualFold(forestRoot, domainFQDN) {
		rootEntries, rootErr := client.search(ctx, forestRootDN, 0, filterPresent("objectClass"), []string{
			"name", "objectSid", "dNSHostName",
		}, false, paging)
		if rootErr != nil || len(rootEntries) == 0 {
			if rootErr == nil {
				rootErr = errors.New("forest root domain object not found")
			}
			forestEntry = nil
			message := "AD forest root lookup failed: " + rootErr.Error()
			forestWarnings = append(forestWarnings, message)
			markIncomplete(message)
		} else {
			forestEntry = &rootEntries[0]
		}
	}
	forestSID := ""
	if forestEntry != nil {
		forestSID = parseSID(forestEntry.first("objectSid"))
	}
	if forestSID == "" && strings.EqualFold(forestRoot, domainFQDN) {
		forestSID = domainSID
	}
	forestName := dnFirstCN(forestRootDN)
	if forestEntry != nil {
		forestName = firstNonEmpty(forestEntry.first("name"), forestName)
	}
	snapshot.Forest = &ADForest{
		RootDomain: forestRoot,
		Name:       firstNonEmpty(forestName, forestRoot),
		SID:        forestSID,
	}
	realDomains := map[string]bool{normalizeADFQDN(domainFQDN): true}
	snapshot.Domains = append(snapshot.Domains, ADDomain{
		FQDN:             domainFQDN,
		NetBIOS:          netbios,
		SID:              domainSID,
		ForestRootDomain: forestRoot,
		Extra: map[string]any{
			"base_dn":     baseDN,
			"dns":         domainEntry.first("dnsHostName"),
			"domain_fqdn": domainFQDN,
		},
	})
	ensureRealDomain := func(fqdn, targetBase string, entry *ldapEntry) {
		fqdn = normalizeADFQDN(fqdn)
		if fqdn == "" || realDomains[fqdn] {
			return
		}
		realDomains[fqdn] = true
		domain := ADDomain{
			FQDN:             fqdn,
			ForestRootDomain: forestRoot,
			Extra: map[string]any{
				"domain_fqdn": fqdn,
			},
		}
		if targetBase != "" {
			domain.Extra["base_dn"] = targetBase
		} else {
			domain.Extra["base_dn"] = fqdnToDN(fqdn)
		}
		if entry != nil {
			domain.SID = parseSID(entry.first("objectSid"))
			domain.NetBIOS = domainNetBIOS(ctx, client, configDN, targetBase, paging)
			domain.Extra["dns"] = entry.first("dnsHostName")
		}
		snapshot.Domains = append(snapshot.Domains, domain)
	}
	if forestRoot != "" && !strings.EqualFold(forestRoot, domainFQDN) {
		ensureRealDomain(forestRoot, forestRootDN, forestEntry)
	}

	domainTargets := []adCollectTarget{{
		URL: opts.URL, BaseDN: baseDN, FQDN: strings.ToLower(domainFQDN),
		Client: client, Paging: paging, Primary: true,
	}}
	extraClients := make([]*ldapClient, 0, len(opts.ExtraDomains))
	defer func() {
		for _, extraClient := range extraClients {
			extraClient.close()
		}
	}()
	for _, extra := range opts.ExtraDomains {
		if extra.BaseDN == "" || strings.EqualFold(extra.BaseDN, baseDN) {
			continue
		}
		fqdn := strings.ToLower(strings.Trim(strings.TrimSpace(extra.FQDN), "."))
		if fqdn == "" {
			fqdn = dnToFQDN(extra.BaseDN)
		}
		if fqdn == "" {
			markIncomplete("AD extra domain has neither base_dn nor fqdn")
			continue
		}
		targetClient := client
		targetPaging := paging
		if extra.URL != "" && !sameLDAPURL(extra.URL, opts.URL) {
			dialOpts := opts
			dialOpts.URL = extra.URL
			conn, dialErr := dialLDAP(ctx, dialOpts)
			if dialErr != nil {
				markIncomplete(fmt.Sprintf("AD domain %s connect failed: %v", fqdn, dialErr))
				continue
			}
			extraClients = append(extraClients, conn)
			targetClient = conn
			if extraDSE, dseErr := rootDSE(ctx, conn); dseErr == nil {
				targetPaging = supportsPaging(extraDSE)
			}
		}
		entries, lookupErr := targetClient.search(ctx, extra.BaseDN, 0, filterPresent("objectClass"), []string{
			"name", "objectGUID", "objectSid", "dnsHostName",
		}, false, targetPaging)
		if lookupErr != nil || len(entries) == 0 {
			if lookupErr == nil {
				lookupErr = errors.New("domain object not found")
			}
			markIncomplete(fmt.Sprintf("AD domain %s lookup failed: %v", fqdn, lookupErr))
			continue
		}
		ensureRealDomain(fqdn, extra.BaseDN, &entries[0])
		domainTargets = append(domainTargets, adCollectTarget{
			URL: extra.URL, BaseDN: extra.BaseDN, FQDN: fqdn,
			Client: targetClient, Paging: targetPaging,
		})
	}

	directoryTargets := domainTargets
	if opts.GlobalCatalog {
		if configDN != "" {
			partitions, partErr := client.search(ctx, "CN=Partitions,"+configDN, 2,
				filterEqual("objectClass", "crossRef"),
				[]string{"nCName", "dnsRoot", "nETBIOSName"}, true, paging)
			if partErr != nil {
				markIncomplete("AD global catalog partitions lookup failed: " + partErr.Error())
			} else {
				for _, entry := range partitions {
					fqdn := strings.ToLower(strings.Trim(strings.TrimSpace(entry.first("dnsRoot")), "."))
					partBase := strings.TrimSpace(entry.first("nCName"))
					if fqdn == "" {
						fqdn = dnToFQDN(partBase)
					}
					if fqdn == "" || realDomains[fqdn] {
						continue
					}
					realDomains[fqdn] = true
					domain := ADDomain{
						FQDN:             fqdn,
						NetBIOS:          strings.TrimSpace(entry.first("nETBIOSName")),
						ForestRootDomain: forestRoot,
						Extra: map[string]any{
							"base_dn":     partBase,
							"domain_fqdn": fqdn,
						},
					}
					if partBase != "" {
						partEntries, partLookupErr := client.search(ctx, partBase, 0, filterPresent("objectClass"), []string{
							"name", "objectSid", "dNSHostName",
						}, false, paging)
						if partLookupErr != nil {
							forestWarnings = append(forestWarnings, fmt.Sprintf("AD GC domain %s lookup failed: %v", fqdn, partLookupErr))
						} else if len(partEntries) > 0 {
							domain.SID = parseSID(partEntries[0].first("objectSid"))
							domain.Extra["dns"] = partEntries[0].first("dNSHostName")
						}
					}
					snapshot.Domains = append(snapshot.Domains, domain)
				}
			}
		}
		directoryTargets = make([]adCollectTarget, 0, len(snapshot.Domains)+len(domainTargets))
		for _, domain := range snapshot.Domains {
			if domain.IsTrust {
				continue
			}
			fqdn := strings.ToLower(strings.Trim(strings.TrimSpace(domain.FQDN), "."))
			if fqdn == "" {
				continue
			}
			base := strings.TrimSpace(stringValue(domain.Extra["base_dn"]))
			if base == "" {
				base = fqdnToDN(fqdn)
			}
			directoryTargets = append(directoryTargets, adCollectTarget{
				URL: opts.URL, BaseDN: base, FQDN: fqdn,
				Client: client, Paging: paging, GlobalCatalog: true,
			})
		}
		for _, target := range domainTargets {
			if target.Client != client {
				directoryTargets = append(directoryTargets, target)
			}
		}
	}

	// Trusts are collected per reachable domain naming context.
	trustTargets := append([]adCollectTarget(nil), domainTargets...)
	if opts.GlobalCatalog {
		seenTrust := map[string]bool{}
		for _, target := range trustTargets {
			seenTrust[strings.ToLower(target.FQDN)] = true
		}
		for _, domain := range snapshot.Domains {
			if domain.IsTrust || seenTrust[strings.ToLower(domain.FQDN)] {
				continue
			}
			seenTrust[strings.ToLower(domain.FQDN)] = true
			base := strings.TrimSpace(stringValue(domain.Extra["base_dn"]))
			if base == "" {
				base = fqdnToDN(domain.FQDN)
			}
			trustTargets = append(trustTargets, adCollectTarget{
				BaseDN: base, FQDN: strings.ToLower(domain.FQDN), Client: client, Paging: paging,
			})
		}
	}
	if configDN != "" {
		for _, target := range trustTargets {
			trusts, trustErr := target.Client.search(ctx, "CN=System,"+target.BaseDN, 2,
				filterEqual("objectClass", "trustedDomain"), []string{
					"trustPartner", "flatName", "trustDirection", "trustType", "trustAttributes", "securityIdentifier",
				}, true, target.Paging)
			if trustErr != nil {
				markIncomplete(fmt.Sprintf("AD %s trusts lookup failed: %v", target.FQDN, trustErr))
				continue
			}
			for _, entry := range trusts {
				partner := strings.ToLower(strings.TrimSpace(entry.first("trustPartner")))
				if partner == "" {
					continue
				}
				attrs := parseLDAPInt(entry.first("trustAttributes"))
				snapshot.Domains = append(snapshot.Domains, ADDomain{
					FQDN:            partner,
					NetBIOS:         entry.first("flatName"),
					SID:             parseSID(entry.first("securityIdentifier")),
					IsTrust:         true,
					TrustPartner:    partner,
					TrustDirection:  trustDirection(entry.first("trustDirection")),
					TrustType:       trustType(entry.first("trustType")),
					TrustAttributes: fmt.Sprintf("0x%x", attrs),
					TrustTransitive: attrs&0x8 != 0 || attrs&0x20 != 0,
					TrustSelective:  attrs&0x10 != 0,
					TrustSIDFilter:  attrs&0x4 != 0,
					Extra: map[string]any{
						"trusted_by":  target.FQDN,
						"domain_fqdn": target.FQDN,
					},
				})
			}
		}
	}

	// Directory objects are searched once per domain, or once across the
	// forest in Global Catalog mode.
	seenComputers := map[string]bool{}
	seenUsers := map[string]bool{}
	seenGroups := map[string]bool{}
	domainSet := func(fqdn string, target adCollectTarget, entry *ldapEntry) string {
		fqdn = strings.ToLower(strings.Trim(strings.TrimSpace(fqdn), "."))
		if fqdn == "" {
			fqdn = target.FQDN
		}
		if opts.GlobalCatalog && fqdn != "" && !realDomains[fqdn] {
			// A GC object revealed a naming context not listed in partitions;
			// add it so the object is attributed rather than silently dropped.
			ensureRealDomain(fqdn, fqdnToDN(fqdn), nil)
		}
		return fqdn
	}
	computerAttrs := []string{
		"objectGUID", "objectSid", "sAMAccountName", "dNSHostName", "name", "operatingSystem",
		"operatingSystemVersion", "userAccountControl", "memberOf", "servicePrincipalName",
		"msDS-AllowedToDelegateTo", "whenChanged",
	}
	userAttrs := []string{
		"objectGUID", "objectSid", "sAMAccountName", "userPrincipalName", "displayName",
		"userAccountControl", "memberOf", "servicePrincipalName", "mail", "title", "department",
		"msDS-AllowedToDelegateTo", "lastLogonTimestamp", "pwdLastSet", "whenChanged",
	}
	groupAttrs := []string{
		"objectGUID", "objectSid", "sAMAccountName", "cn", "name", "description", "groupType",
		"member", "whenChanged",
	}
	for _, target := range directoryTargets {
		computerEntries, compErr := target.Client.search(ctx, target.BaseDN, 2,
			filterAnd(filterEqual("objectClass", "computer"), filterNot(filterEqual("isDeleted", "TRUE"))),
			computerAttrs, false, target.Paging)
		if compErr != nil {
			markIncomplete(fmt.Sprintf("AD %s computers lookup failed: %v", target.FQDN, compErr))
		} else {
			for _, entry := range computerEntries {
				entryDomain := domainSet(dnToFQDN(entry.DN), target, &entry)
				dedupeKey := strings.ToLower(parseObjectGUID(entry.first("objectGUID")) + "|" + parseSID(entry.first("objectSid")))
				if dedupeKey == "|" {
					dedupeKey = strings.ToLower(entry.DN)
				}
				if seenComputers[dedupeKey] {
					continue
				}
				seenComputers[dedupeKey] = true
				uac := parseLDAPInt(entry.first("userAccountControl"))
				spns := entry.all("servicePrincipalName")
				fqdn := strings.TrimSpace(entry.first("dNSHostName"))
				name := strings.TrimSpace(entry.first("name"))
				sam := strings.TrimSuffix(strings.TrimSpace(entry.first("sAMAccountName")), "$")
				if fqdn == "" && name != "" {
					fqdn = name + "." + entryDomain
				}
				if name == "" {
					name = sam
				}
				if name == "" && fqdn != "" {
					name = strings.Split(fqdn, ".")[0]
				}
				isDC := uac&0x2000 != 0
				if !isDC {
					for _, spn := range spns {
						if strings.HasPrefix(strings.ToLower(spn), "ldap/") {
							isDC = true
							break
						}
					}
				}
				roles := make([]string, 0, 2)
				if isDC {
					roles = append(roles, "domain_controller")
				}
				for _, spn := range spns {
					lower := strings.ToLower(spn)
					switch {
					case strings.HasPrefix(lower, "mssqlsvc/"):
						roles = appendUnique(roles, "sql_server")
					case strings.HasPrefix(lower, "exchange") || strings.HasPrefix(lower, "smtp/"):
						roles = appendUnique(roles, "exchange")
					}
				}
				ipAddresses := []string{}
				if opts.ResolveDNS && fqdn != "" {
					lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
					addrs, _ := net.DefaultResolver.LookupHost(lookupCtx, fqdn)
					cancel()
					for _, addr := range addrs {
						if net.ParseIP(addr) != nil {
							ipAddresses = appendUnique(ipAddresses, addr)
						}
					}
				}
				allowed := entry.all("msDS-AllowedToDelegateTo")
				extra := map[string]any{
					"distinguished_name": entry.DN,
					"uac":                uac,
					"when_changed":       entry.first("whenChanged"),
					"domain_fqdn":        entryDomain,
				}
				if len(allowed) > 0 {
					extra["allowed_to_delegate_to"] = allowed
				}
				snapshot.Computers = append(snapshot.Computers, ADComputer{
					ObjectGUID:         parseObjectGUID(entry.first("objectGUID")),
					ObjectSID:          parseSID(entry.first("objectSid")),
					SAMAccountName:     sam,
					Hostname:           name,
					FQDN:               strings.ToLower(fqdn),
					OperatingSystem:    strings.TrimSpace(entry.first("operatingSystem")),
					OperatingSystemVer: strings.TrimSpace(entry.first("operatingSystemVersion")),
					IPAddresses:        ipAddresses,
					Roles:              roles,
					IsDomainController: isDC,
					AccountEnabled:     uac&0x0002 == 0,
					UAC:                uac,
					Delegation:         delegationFromUAC(uac, allowed),
					SPNs:               spns,
					MemberOfDNs:        entry.all("memberOf"),
					DomainFQDN:         entryDomain,
					Extra:              extra,
				})
			}
		}

		userEntries, userErr := target.Client.search(ctx, target.BaseDN, 2,
			filterAnd(filterEqual("objectClass", "user"), filterNot(filterEqual("objectClass", "computer"))),
			userAttrs, false, target.Paging)
		if userErr != nil {
			markIncomplete(fmt.Sprintf("AD %s users lookup failed: %v", target.FQDN, userErr))
		} else {
			for _, entry := range userEntries {
				entryDomain := domainSet(dnToFQDN(entry.DN), target, &entry)
				dedupeKey := strings.ToLower(parseObjectGUID(entry.first("objectGUID")) + "|" + parseSID(entry.first("objectSid")))
				if dedupeKey == "|" {
					dedupeKey = strings.ToLower(entry.DN)
				}
				if seenUsers[dedupeKey] {
					continue
				}
				seenUsers[dedupeKey] = true
				uac := parseLDAPInt(entry.first("userAccountControl"))
				sid := parseSID(entry.first("objectSid"))
				memberOf := entry.all("memberOf")
				groupNames := make([]string, 0, len(memberOf))
				roles := make([]string, 0, 2)
				isAdmin := sidRID(sid) == 500
				for _, dn := range memberOf {
					groupName := dnFirstCN(dn)
					if groupName == "" {
						continue
					}
					groupNames = appendUnique(groupNames, groupName)
					if isPrivilegedGroupName(groupName) {
						isAdmin = true
						roles = appendUnique(roles, groupName)
					}
				}
				spns := entry.all("servicePrincipalName")
				subtype := "user"
				if len(spns) > 0 {
					subtype = "service_account"
				}
				allowed := entry.all("msDS-AllowedToDelegateTo")
				extra := map[string]any{
					"distinguished_name": entry.DN,
					"uac":                uac,
					"last_logon":         entry.first("lastLogonTimestamp"),
					"pwd_last_set":       entry.first("pwdLastSet"),
					"when_changed":       entry.first("whenChanged"),
					"domain_fqdn":        entryDomain,
				}
				if len(spns) > 0 {
					extra["service_principal_names"] = spns
				}
				if len(allowed) > 0 {
					extra["allowed_to_delegate_to"] = allowed
				}
				snapshot.Users = append(snapshot.Users, ADUser{
					ObjectGUID:     parseObjectGUID(entry.first("objectGUID")),
					ObjectSID:      sid,
					SAMAccountName: strings.TrimSpace(entry.first("sAMAccountName")),
					UPN:            strings.ToLower(strings.TrimSpace(entry.first("userPrincipalName"))),
					DisplayName:    strings.TrimSpace(entry.first("displayName")),
					Email:          strings.TrimSpace(entry.first("mail")),
					Title:          strings.TrimSpace(entry.first("title")),
					Department:     strings.TrimSpace(entry.first("department")),
					Subtype:        subtype,
					AccountEnabled: uac&0x0002 == 0,
					UAC:            uac,
					Delegation:     delegationFromUAC(uac, allowed),
					IsAdmin:        isAdmin,
					Roles:          roles,
					MemberOfDNs:    memberOf,
					SPNs:           spns,
					GroupNames:     groupNames,
					DomainFQDN:     entryDomain,
					Extra:          extra,
				})
			}
		}

		groupEntries, groupErr := target.Client.search(ctx, target.BaseDN, 2,
			filterEqual("objectClass", "group"), groupAttrs, false, target.Paging)
		if groupErr != nil {
			markIncomplete(fmt.Sprintf("AD %s groups lookup failed: %v", target.FQDN, groupErr))
		} else {
			for _, entry := range groupEntries {
				entryDomain := domainSet(dnToFQDN(entry.DN), target, &entry)
				dedupeKey := strings.ToLower(parseObjectGUID(entry.first("objectGUID")) + "|" + parseSID(entry.first("objectSid")))
				if dedupeKey == "|" {
					dedupeKey = strings.ToLower(entry.DN)
				}
				if seenGroups[dedupeKey] {
					continue
				}
				seenGroups[dedupeKey] = true
				sid := parseSID(entry.first("objectSid"))
				name := strings.TrimSpace(entry.first("cn"))
				if name == "" {
					name = strings.TrimSpace(entry.first("name"))
				}
				snapshot.Groups = append(snapshot.Groups, ADGroup{
					ObjectGUID:     parseObjectGUID(entry.first("objectGUID")),
					ObjectSID:      sid,
					SAMAccountName: strings.TrimSpace(entry.first("sAMAccountName")),
					DisplayName:    name,
					Description:    strings.TrimSpace(entry.first("description")),
					IsAdmin:        isPrivilegedGroupName(name) || isPrivilegedGroupRID(sidRID(sid)),
					MemberDNs:      entry.all("member"),
					DomainFQDN:     entryDomain,
					Extra: map[string]any{
						"distinguished_name": entry.DN,
						"group_type":         entry.first("groupType"),
						"when_changed":       entry.first("whenChanged"),
						"domain_fqdn":        entryDomain,
					},
				})
			}
		}
	}

	// Structured directory objects (ACL / OU / GPO) are collected per explicit
	// domain so each row retains its real domain anchor.
	if opts.CollectACL {
		total := 0
		aclWarnings := make([]string, 0)
		for _, target := range domainTargets {
			start := len(snapshot.ACLs)
			cap := collectADACLs(ctx, target.Client, target.BaseDN, target.Paging, snapshot)
			for i := start; i < len(snapshot.ACLs); i++ {
				snapshot.ACLs[i].DomainFQDN = target.FQDN
			}
			total += len(snapshot.ACLs) - start
			if cap.State == "error" {
				message := target.FQDN + ": " + cap.LastError
				aclWarnings = append(aclWarnings, message)
				markIncomplete("AD ACL " + message)
			}
			if list, ok := cap.Detail["warnings"].([]string); ok {
				for _, item := range list {
					aclWarnings = append(aclWarnings, target.FQDN+": "+item)
				}
			}
		}
		cap := CapabilityResult{Key: "ad_acl", State: "ready", Detail: map[string]any{"entries": total}}
		if total == 0 {
			if len(aclWarnings) > 0 {
				cap.State = "error"
				cap.LastError = aclWarnings[0]
			} else {
				cap.State = "empty"
			}
		}
		if len(aclWarnings) > 0 {
			cap.Detail["warnings"] = aclWarnings
		}
		snapshot.Capabilities = append(snapshot.Capabilities, cap)
	} else {
		snapshot.Capabilities = append(snapshot.Capabilities, CapabilityResult{
			Key: "ad_acl", State: "unsupported", LastError: "ACL collection disabled in source config",
		})
	}

	if opts.CollectADCS {
		startAuthorities := len(snapshot.ADCSAuthorities)
		startTemplates := len(snapshot.ADCSTemplates)
		cap := collectADCS(ctx, client, configDN, paging, snapshot)
		assignADCSDomains(
			snapshot.ADCSAuthorities[startAuthorities:],
			snapshot.ADCSTemplates[startTemplates:],
			realDomains, forestRoot, domainFQDN,
		)
		if cap.State == "error" {
			markIncomplete("ADCS: " + cap.LastError)
		}
		snapshot.Capabilities = append(snapshot.Capabilities, cap)
	} else {
		snapshot.Capabilities = append(snapshot.Capabilities, CapabilityResult{
			Key: "ad_adcs", State: "unsupported", LastError: "ADCS collection disabled in source config",
		})
	}

	if opts.CollectOUGPO {
		totalOU, totalGPO := 0, 0
		ouWarnings := make([]string, 0)
		for _, target := range domainTargets {
			startOU := len(snapshot.OUs)
			startGPO := len(snapshot.GPOs)
			cap := collectADOUGPO(ctx, target.Client, target.BaseDN, target.Paging, snapshot)
			for i := startOU; i < len(snapshot.OUs); i++ {
				snapshot.OUs[i].DomainFQDN = target.FQDN
			}
			for i := startGPO; i < len(snapshot.GPOs); i++ {
				snapshot.GPOs[i].DomainFQDN = target.FQDN
			}
			totalOU += len(snapshot.OUs) - startOU
			totalGPO += len(snapshot.GPOs) - startGPO
			if cap.State == "error" {
				message := target.FQDN + ": " + cap.LastError
				ouWarnings = append(ouWarnings, message)
				markIncomplete("AD OU/GPO " + message)
			}
			if list, ok := cap.Detail["warnings"].([]string); ok {
				for _, item := range list {
					ouWarnings = append(ouWarnings, target.FQDN+": "+item)
				}
			}
		}
		cap := CapabilityResult{Key: "ad_ou_gpo", State: "ready", Detail: map[string]any{
			"ous": totalOU, "gpos": totalGPO,
		}}
		if totalOU+totalGPO == 0 {
			if len(ouWarnings) > 0 {
				cap.State = "error"
				cap.LastError = ouWarnings[0]
			} else {
				cap.State = "empty"
			}
		}
		if len(ouWarnings) > 0 {
			cap.Detail["warnings"] = ouWarnings
		}
		snapshot.Capabilities = append(snapshot.Capabilities, cap)
	} else {
		snapshot.Capabilities = append(snapshot.Capabilities, CapabilityResult{
			Key: "ad_ou_gpo", State: "unsupported", LastError: "OU/GPO collection disabled in source config",
		})
	}

	directoryDetail := map[string]any{
		"domain":         domainFQDN,
		"domains":        len(realDomains),
		"full":           snapshot.Full,
		"complete":       snapshot.Complete,
		"computers":      len(snapshot.Computers),
		"users":          len(snapshot.Users),
		"groups":         len(snapshot.Groups),
		"global_catalog": opts.GlobalCatalog,
	}
	if len(warnings) > 0 {
		directoryDetail["warnings"] = warnings
	}
	if len(forestWarnings) > 0 {
		directoryDetail["forest_warnings"] = forestWarnings
	}
	if snapshot.Forest != nil {
		directoryDetail["forest_root"] = snapshot.Forest.RootDomain
		directoryDetail["forest_root_sid_present"] = strings.TrimSpace(snapshot.Forest.SID) != ""
	}
	directoryState := "ready"
	if len(snapshot.Computers)+len(snapshot.Users)+len(snapshot.Groups) == 0 {
		if !snapshot.Complete {
			directoryState = "error"
		} else {
			directoryState = "empty"
		}
	}
	primaryCapability := CapabilityResult{Key: "ad_directory", State: directoryState, Detail: directoryDetail}
	if directoryState == "error" && len(warnings) > 0 {
		primaryCapability.LastError = warnings[0]
	}
	snapshot.Capabilities = append([]CapabilityResult{primaryCapability}, snapshot.Capabilities...)
	return snapshot, nil
}
