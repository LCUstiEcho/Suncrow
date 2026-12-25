package db

// Risk match strength is derived from the immutable matcher reasons. Keeping
// it out of storage means historical rows are classified without a backfill
// and the matcher remains the single source of truth.
const (
	RiskMatchStrengthStrong  = "strong"
	RiskMatchStrengthMedium  = "medium"
	RiskMatchStrengthWeak    = "weak"
	RiskMatchStrengthUnknown = "unknown"
)

func RiskMatchStrengthFromReasons(reasons []string) string {
	medium := false
	weak := false
	for _, reason := range reasons {
		switch reason {
		case "cpe_exact_version":
			return RiskMatchStrengthStrong
		case "cpe_vendor_product_wildcard", "cpe_product_wildcard", "product_name_fingerprint":
			medium = true
		case "product_token_fallback":
			weak = true
		}
	}
	if medium {
		return RiskMatchStrengthMedium
	}
	if weak {
		return RiskMatchStrengthWeak
	}
	return RiskMatchStrengthUnknown
}

func riskMatchStrengthSQL(alias string) string {
	return `(CASE
		WHEN 'cpe_exact_version' = ANY(` + alias + `.match_reasons) THEN 'strong'
		WHEN 'cpe_vendor_product_wildcard' = ANY(` + alias + `.match_reasons)
		  OR 'cpe_product_wildcard' = ANY(` + alias + `.match_reasons)
		  OR 'product_name_fingerprint' = ANY(` + alias + `.match_reasons) THEN 'medium'
		WHEN 'product_token_fallback' = ANY(` + alias + `.match_reasons) THEN 'weak'
		ELSE 'unknown'
	END)`
}

func riskMatchStrengthOrderSQL(alias string) string {
	return `(CASE
		WHEN 'cpe_exact_version' = ANY(` + alias + `.match_reasons) THEN 0
		WHEN 'cpe_vendor_product_wildcard' = ANY(` + alias + `.match_reasons)
		  OR 'cpe_product_wildcard' = ANY(` + alias + `.match_reasons)
		  OR 'product_name_fingerprint' = ANY(` + alias + `.match_reasons) THEN 1
		WHEN 'product_token_fallback' = ANY(` + alias + `.match_reasons) THEN 2
		ELSE 3
	END)`
}
