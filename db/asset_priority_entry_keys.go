package db

import (
	"fmt"
	"net/url"
	"strings"
)

// NormalizeAssetPriorityURL mirrors the entry-key URL normalization used by
// the scorer: drop userinfo, query and fragment, trim the trailing slash and
// keep an explicit root path.
func NormalizeAssetPriorityURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

func assetPriorityURLMatches(left, right string) bool {
	left = strings.ToLower(strings.TrimRight(strings.TrimSpace(left), "/"))
	right = strings.ToLower(strings.TrimRight(strings.TrimSpace(right), "/"))
	return left != "" && left == right
}

// ResolveAssetPriorityEntryKeyFromRefs picks the persisted entry that best
// matches a concrete target for one external asset. rawURL identifies a web
// endpoint; serviceKey is a normalized host:port/protocol key. When the
// target has no exact persisted entry (for example because the score has not
// been generated yet), the most specific constructed key is returned.
func ResolveAssetPriorityEntryKeyFromRefs(refs []AssetPriorityEntryRef, rawURL, serviceKey string) (string, string) {
	if normalized := NormalizeAssetPriorityURL(rawURL); normalized != "" {
		for _, ref := range refs {
			if ref.EntryKind == "web_endpoint" && assetPriorityURLMatches(ref.EntryKey, normalized) {
				return ref.EntryKind, ref.EntryKey
			}
		}
		return "web_endpoint", normalized
	}
	serviceKey = strings.ToLower(strings.TrimRight(strings.TrimSpace(serviceKey), "/"))
	if serviceKey != "" {
		for _, ref := range refs {
			if ref.EntryKind == "network_service" && strings.EqualFold(strings.TrimRight(ref.EntryKey, "/"), serviceKey) {
				return ref.EntryKind, ref.EntryKey
			}
		}
		for _, ref := range refs {
			if ref.EntryKind == "network_service" && strings.HasPrefix(strings.ToLower(ref.EntryKey), serviceKey+"/") {
				return ref.EntryKind, ref.EntryKey
			}
		}
		return "network_service", serviceKey
	}
	for _, ref := range refs {
		if ref.EntryKind == "asset" {
			return ref.EntryKind, ref.EntryKey
		}
	}
	return "asset", "self"
}

// ResolveAssetPriorityEntryKey is the store-backed counterpart of
// ResolveAssetPriorityEntryKeyFromRefs. It only reads persisted entry rows and
// never fails when the asset has no scores yet.
func (s *AssetStore) ResolveAssetPriorityEntryKey(assetID int64, rawURL, serviceKey string) (string, string, error) {
	if s == nil || s.db == nil {
		return "", "", fmt.Errorf("asset store is unavailable")
	}
	refs, err := s.AssetPriorityEntryRefs([]int64{assetID})
	if err != nil {
		return "", "", err
	}
	kind, key := ResolveAssetPriorityEntryKeyFromRefs(refs, rawURL, serviceKey)
	return kind, key, nil
}
