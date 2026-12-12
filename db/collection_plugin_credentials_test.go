package db

import (
	"reflect"
	"testing"
)

func TestNormalizeCollectionCredentialValues(t *testing.T) {
	got, err := normalizeCollectionCredentialValues(map[string]string{
		" API_KEY ": " key-123 ",
		"token":     "token-456",
		"empty":     "",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"api_key": "key-123", "token": "token-456"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("values = %#v, want %#v", got, want)
	}
}

func TestNormalizeCollectionCredentialValuesRejectsUnsafeValues(t *testing.T) {
	if _, err := normalizeCollectionCredentialValues(map[string]string{"bad name": "x"}); err == nil {
		t.Fatal("expected invalid field name rejection")
	}
	if _, err := normalizeCollectionCredentialValues(map[string]string{"api_key": "line1\nline2"}); err == nil {
		t.Fatal("expected newline rejection")
	}
	if _, err := normalizeCollectionCredentialValues(map[string]string{"api_key": " "}); err == nil {
		t.Fatal("expected empty value rejection")
	}
}

func TestCollectionCredentialFieldsAreSorted(t *testing.T) {
	got := collectionCredentialFields(map[string]string{"token": "x", "api_key": "y"})
	want := []string{"api_key", "token"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fields = %#v, want %#v", got, want)
	}
}
