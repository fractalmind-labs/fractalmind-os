package agent

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// moveRuntimes reads the names one contract function accepts.
func moveRuntimes(t *testing.T, source, function string) []string {
	t.Helper()
	_, body, ok := strings.Cut(source, "public fun "+function+"(")
	if !ok {
		t.Fatal("contract function not found:", function)
	}
	body, _, _ = strings.Cut(body, "\n    }")
	names := []string{}
	for _, m := range regexp.MustCompile(`b"([a-z0-9-]+)"`).FindAllStringSubmatch(body, -1) {
		names = append(names, m[1])
	}
	if strings.Contains(body, "AGENT_MANAGER_RUNTIME") {
		m := regexp.MustCompile(`const AGENT_MANAGER_RUNTIME: vector<u8> = b"([a-z0-9-]+)"`).FindStringSubmatch(source)
		if m == nil {
			t.Fatal("contract constant not found")
		}
		names = append(names, m[1])
	}
	slices.Sort(names)
	return names
}

func TestDeclaredAbilitiesMatchTheContract(t *testing.T) {
	raw, err := os.ReadFile("../../../../protocols/fractalmind-protocol/contracts/protocol/sources/host.move")
	if err != nil {
		t.Skip("contract source is not next to this checkout")
	}
	declared := Abilities()
	if want, got := moveRuntimes(t, string(raw), "runtime_known"), slices.Sorted(maps.Keys(declared)); !slices.Equal(want, got) {
		t.Fatalf("contract records %v, declared %v", want, got)
	}
	controllable := []string{}
	for name, a := range declared {
		if a.Control != "none" {
			controllable = append(controllable, name)
		}
	}
	slices.Sort(controllable)
	if want := moveRuntimes(t, string(raw), "runtime_controllable"); !slices.Equal(want, controllable) {
		t.Fatalf("contract controls %v, declared %v", want, controllable)
	}
}

func TestDiscoveryReportsOnlyDeclaredRuntimes(t *testing.T) {
	inventory, _, err := NewNativeInventory(map[string]string{"files": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"tmux-observe"}
	for _, row := range inventory.Discover().Instances {
		names = append(names, row.Runtime)
	}
	for _, name := range names {
		if a, ok := Abilities()[name]; !ok || !slices.Contains(a.Observe, "running") {
			t.Fatal("undeclared runtime:", name)
		}
	}
}

func TestAnAdapterCannotDeclareALimitItDoesNotCheck(t *testing.T) {
	row := func(s string) []byte { return []byte(`{"x":` + s + `}`) }
	if _, err := parseAbilities(row(`{"observe":["running"],"converse":"none","control":"none","checkpoint":"none","budget":"none"}`)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`{"observe":["running"],"converse":"none","control":"none","checkpoint":"none","budget":"tool_calls"}`,
		`{"observe":["running"],"converse":"signed","control":"none","checkpoint":"none","budget":"none"}`,
		`{"observe":["running"],"converse":"none","control":"each_run","checkpoint":"none","budget":"none"}`,
		`{"observe":["thoughts"],"converse":"none","control":"none","checkpoint":"none","budget":"none"}`,
		`{"observe":["running"],"converse":"anything","control":"none","checkpoint":"none","budget":"none"}`,
		`{"observe":["running"],"converse":"none","control":"none","checkpoint":"none"}`,
		`{"observe":["running"],"converse":"none","control":"none","checkpoint":"none","budget":"none","extra":1}`,
	} {
		if _, err := parseAbilities(row(bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestTheAppShowsThisDeclaration(t *testing.T) {
	copied, err := os.ReadFile("../../../../apps/fractalmind-app/src/runtimes.json")
	if err != nil {
		t.Skip("the App is not next to this checkout")
	}
	if string(copied) != string(declaredRuntimes) {
		t.Fatal("copy runtimes.json to apps/fractalmind-app/src as well")
	}
}
