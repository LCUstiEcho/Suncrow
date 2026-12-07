package db

import (
	"reflect"
	"testing"
)

func TestConstrainTaskScopeToAuthorizationNarrows(t *testing.T) {
	task := AuthorizationScope{
		Domains: []string{"corp.example"},
		CIDRs:   []string{"10.0.0.0/8"},
	}
	got, err := constrainTaskScopeToAuthorization(task, [][]byte{
		[]byte(`{"domains":["dc1.corp.example"],"cidrs":["10.10.0.0/16"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := AuthorizationScope{
		Domains: []string{"dc1.corp.example"},
		CIDRs:   []string{"10.10.0.0/16"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("constrained scope = %+v, want %+v", got, want)
	}
}

func TestConstrainTaskScopeToAuthorizationCannotWiden(t *testing.T) {
	task := AuthorizationScope{
		Domains: []string{"dc1.corp.example"},
		CIDRs:   []string{"10.10.0.0/16"},
	}
	got, err := constrainTaskScopeToAuthorization(task, [][]byte{
		[]byte(`{"domains":["corp.example"],"cidrs":["10.0.0.0/8"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, task) {
		t.Fatalf("authorization widened or changed the task scope: %+v", got)
	}
}

func TestConstrainTaskScopeToAuthorizationEmptySnapshotFallsBack(t *testing.T) {
	task := AuthorizationScope{
		Domains: []string{"corp.example"},
		CIDRs:   []string{"10.10.0.0/16"},
	}
	got, err := constrainTaskScopeToAuthorization(task, [][]byte{nil, []byte{}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, task) {
		t.Fatalf("empty authorization snapshot changed the task scope: %+v", got)
	}
}

func TestConstrainTaskScopeToAuthorizationRejectsDisjoint(t *testing.T) {
	task := AuthorizationScope{
		Domains: []string{"corp.example"},
		CIDRs:   []string{"10.10.0.0/16"},
	}
	got, err := constrainTaskScopeToAuthorization(task, [][]byte{
		[]byte(`{"domains":["other.example"],"cidrs":["192.168.0.0/16"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Domains) != 0 || len(got.CIDRs) != 0 {
		t.Fatalf("disjoint authorization left a usable scope: %+v", got)
	}
}

func TestConstrainTaskScopeToAuthorizationUnionsSnapshots(t *testing.T) {
	task := AuthorizationScope{
		Domains: []string{"corp.example"},
		CIDRs:   []string{"10.0.0.0/8"},
	}
	got, err := constrainTaskScopeToAuthorization(task, [][]byte{
		[]byte(`{"domains":["dc1.corp.example"]}`),
		[]byte(`{"cidrs":["10.10.0.0/16"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := AuthorizationScope{
		Domains: []string{"dc1.corp.example"},
		CIDRs:   []string{"10.10.0.0/16"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("union scope = %+v, want %+v", got, want)
	}
}

func TestConstrainTaskScopeToAuthorizationRejectsInvalidSnapshot(t *testing.T) {
	if _, err := constrainTaskScopeToAuthorization(
		AuthorizationScope{Domains: []string{"corp.example"}},
		[][]byte{[]byte(`{"domains":["*.corp.example"]}`)},
	); err == nil {
		t.Fatal("wildcard snapshot was accepted")
	}
}
