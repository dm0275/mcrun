package auth

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestRolePolicy(t *testing.T) {
	p := DefaultPolicy()
	user := Principal{Issuer: "https://auth.example/oidc", Subject: "42", Username: "one"}
	sameName := Principal{Issuer: LocalIssuer, Subject: user.Subject, Username: user.Username}
	for _, test := range []struct {
		role     string
		owner    *Principal
		assigned []Principal
		want     []string
	}{
		{Creator, &sameName, nil, nil},
		{Creator, &sameName, []Principal{user}, []string{"view", "pack"}},
		{Creator, &user, nil, worldActions},
		{Player, &user, nil, nil},
		{Player, nil, []Principal{user}, []string{"view", "pack"}},
		{Operator, nil, []Principal{user}, []string{"view", "start", "stop", "logs", "rcon", "pack"}},
		{Admin, nil, nil, worldActions},
		{"unknown", &user, []Principal{user}, nil},
	} {
		if got := p.For(test.role).WorldActions(user, test.owner, test.assigned); !slices.Equal(got, test.want) {
			t.Errorf("%s got %v want %v", test.role, got, test.want)
		}
	}
}

func TestLoadPolicy(t *testing.T) {
	dir := t.TempDir()
	write := func(raw string) {
		if err := os.WriteFile(filepath.Join(dir, ".authorization.yaml"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("creator:\n  quotas: {maxOwned: 5}\noperator:\n  capabilities: [view.assigned, logs.assigned]\n")
	p, err := LoadPolicy(dir)
	if err != nil || p.Creator.Quotas.MaxOwned != 5 || p.Creator.Quotas.MaxRunning != 2 || !p.Creator.Allows("create") || p.Operator.Allows("start.assigned") {
		t.Fatalf("partial override: %+v %v", p, err)
	}
	for _, raw := range []string{"player: {capabilities: ['*']}", "creator: {capabilities: [delete.assigned]}", "creator: {quotas: {maxOwned: -1}}", "admin: {}", "operator: {typo: true}", "{}\n---\n{}"} {
		write(raw)
		if _, err := LoadPolicy(dir); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestExamplePolicyMatchesDefaults(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile("../../docs/authorization.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".authorization.yaml"), data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := LoadPolicy(dir)
	if err != nil || !reflect.DeepEqual(p, DefaultPolicy()) {
		t.Fatalf("example policy differs from defaults: %+v %v", p, err)
	}
}

func TestPlayerMinimumIsRoleSpecific(t *testing.T) {
	dir := t.TempDir()
	for _, raw := range []string{
		"player: {minPasswordLength: 0}",
		"player: {minPasswordLength: 7}",
		"player: {minPasswordLength: 16}",
		"player: {minPasswordLength: eight}",
		"operator: {minPasswordLength: 8}",
		"creator: {minPasswordLength: 8}",
		"admin: {minPasswordLength: 8}",
	} {
		if err := os.WriteFile(filepath.Join(dir, ".authorization.yaml"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadPolicy(dir); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
