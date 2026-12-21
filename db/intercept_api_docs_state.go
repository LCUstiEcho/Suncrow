package db

import "time"

// ArmAPIDocsHosts persists that actorKey read API documentation on hosts and
// keeps the write gate armed until expiresAt. Expired rows are swept first.
func (d *DB) ArmAPIDocsHosts(actorKey string, hosts []string, ttl time.Duration) error {
	if actorKey == "" || len(hosts) == 0 || ttl <= 0 {
		return nil
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM intercept_api_docs_state WHERE expires_at <= NOW()`); err != nil {
		return err
	}
	expires := time.Now().Add(ttl)
	for _, host := range hosts {
		if host == "" {
			continue
		}
		if _, err := tx.Exec(`
INSERT INTO intercept_api_docs_state(actor_key, host, armed_at, expires_at)
VALUES ($1, $2, NOW(), $3)
ON CONFLICT (actor_key, host) DO UPDATE
SET armed_at = NOW(), expires_at = EXCLUDED.expires_at`, actorKey, host, expires); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// APIDocsHostsArmed reports whether any host has an unexpired armed entry.
func (d *DB) APIDocsHostsArmed(actorKey string, hosts []string) (bool, error) {
	if actorKey == "" || len(hosts) == 0 {
		return false, nil
	}
	var armed bool
	err := d.QueryRow(`SELECT EXISTS(
		SELECT 1 FROM intercept_api_docs_state
		WHERE actor_key=$1 AND host = ANY($2) AND expires_at > NOW())`, actorKey, hosts).Scan(&armed)
	return armed, err
}
