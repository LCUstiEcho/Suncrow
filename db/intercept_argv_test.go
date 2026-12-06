package db

import "testing"

// A database created before argv rules has the old CHECK constraint on
// match_type. Applying the schema again replaces it, idempotently, so an argv
// rule can be stored; an unknown match_type is still refused.
func TestInterceptRulesArgvConstraintMigration(t *testing.T) {
	d := openTargetDB(t)
	// Run the whole migration in a transaction: it hides the argv rows the
	// current schema seeds (which the old constraint would reject), swaps the
	// constraint, and rolls everything back so the shared dev database keeps
	// its rules and current constraint.
	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	insert := func(name, matchType string) error {
		_, err := tx.Exec(`
INSERT INTO intercept_rules(name, enabled, priority, match_target, match_type, pattern, action, message, timeout_enabled, timeout_seconds, timeout_action)
VALUES ($1, true, -1000, 'tool_input', $2, '["git","push"]', 'allow', '', false, 60, 'deny')`,
			name, matchType)
		return err
	}
	// The constraint of an existing database, before this change.
	if _, err := tx.Exec(`DELETE FROM intercept_rules WHERE match_type='argv'`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`ALTER TABLE intercept_rules DROP CONSTRAINT IF EXISTS intercept_rules_match_type_check;
ALTER TABLE intercept_rules ADD CONSTRAINT intercept_rules_match_type_check CHECK (match_type IN ('string', 'regex'))`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`SAVEPOINT old_constraint`); err != nil {
		t.Fatal(err)
	}
	if err := insert("argv migration test old", "argv"); err == nil {
		t.Fatal("the old constraint accepted an argv rule")
	}
	if _, err := tx.Exec(`ROLLBACK TO SAVEPOINT old_constraint`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // idempotent
		if _, err := tx.Exec(schemaSQL); err != nil {
			t.Fatalf("apply schema: %v", err)
		}
	}
	if err := insert("argv migration test new", "argv"); err != nil {
		t.Fatalf("argv rule refused after the migration: %v", err)
	}
	if err := insert("argv migration test bad", "glob"); err == nil {
		t.Fatal("an unknown match_type was accepted")
	}
}
