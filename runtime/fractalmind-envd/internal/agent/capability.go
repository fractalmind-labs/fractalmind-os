package agent

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
)

//go:embed runtimes.json
var declaredRuntimes []byte

// Ability is what an adapter really does, declared once for envd and the App
// (#51). It describes an adapter; it authorizes nothing. The contract, the
// signed command and the execution path decide what may run.
type Ability struct {
	// Observe: running (its process is seen), output (its terminal can be read
	// on the same computer), receipts (signed results on the chain).
	Observe []string `json:"observe"`
	// Converse: none, session (typed into its own session, unlimited by
	// FractalMind), signed (a signed message under a standing permission).
	Converse string `json:"converse"`
	// Control: none, deliver_and_stop (hands over a goal and ends the session),
	// each_run (every Run needs its own authority).
	Control string `json:"control"`
	// Checkpoint: none, each_tool (authority is read again before every tool).
	Checkpoint string `json:"checkpoint"`
	// Budget: none, tool_calls (calls past the limit do not run).
	Budget string `json:"budget"`
}

func parseAbilities(raw []byte) (map[string]Ability, error) {
	var out map[string]Ability
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil {
		return nil, err
	}
	for name, a := range out {
		for _, o := range a.Observe {
			if !slices.Contains([]string{"running", "output", "receipts"}, o) {
				return nil, fmt.Errorf("%s: unknown observation %q", name, o)
			}
		}
		for _, f := range []struct {
			value string
			known []string
		}{
			{a.Converse, []string{"none", "session", "signed"}},
			{a.Control, []string{"none", "deliver_and_stop", "each_run"}},
			{a.Checkpoint, []string{"none", "each_tool"}},
			{a.Budget, []string{"none", "tool_calls"}},
		} {
			if !slices.Contains(f.known, f.value) {
				return nil, fmt.Errorf("%s: unknown ability %q", name, f.value)
			}
		}
		// A limit nobody checks at a tool is not a limit.
		if a.Checkpoint == "none" && (a.Budget != "none" || a.Converse == "signed" || a.Control == "each_run") {
			return nil, fmt.Errorf("%s: declares limits without a checkpoint", name)
		}
	}
	return out, nil
}

// Abilities returns every declared adapter by the runtime name that Hosts
// report and the contract records.
func Abilities() map[string]Ability {
	out, err := parseAbilities(declaredRuntimes)
	if err != nil {
		panic("embedded runtimes.json: " + err.Error())
	}
	return out
}
