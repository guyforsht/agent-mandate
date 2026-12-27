package main

import (
	"os"
	"testing"

	"agent-mandate/internal/person"
)

func TestAddCompany(t *testing.T) {
	t.Chdir(t.TempDir())
	path, err := addCompany("company-a")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v, want 600", info.Mode(), err)
	}
	list, err := person.Load(companiesPath)
	if err != nil {
		t.Fatal(err)
	}
	if name, ok := list.Identify(string(secret)); !ok || name != "company-a" {
		t.Errorf("the secret belongs to %q", name)
	}
	if _, err := addCompany("company-a"); err == nil {
		t.Error("a second run replaced the secret")
	}
	if _, err := addCompany("../company"); err == nil {
		t.Error("accepted a name that is not safe in a path")
	}
}
