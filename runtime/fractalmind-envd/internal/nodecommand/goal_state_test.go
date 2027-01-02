package nodecommand

import (
	"context"
	"encoding/binary"
	"testing"
)

func clockObject(id moveAddress, ms uint64) ChainObject {
	return ChainObject{ID: id.String(), Type: "0x2::clock::Clock", Version: 1, Shared: true, Content: binary.LittleEndian.AppendUint64(append([]byte(nil), id[:]...), ms)}
}

func TestGoalStateStopsNewWorkForEveryReason(t *testing.T) {
	clock := func(t *testing.T, f *chainFixture, ms uint64) {
		t.Helper()
		id := addressNumber(6)
		f.objects[id.String()] = clockObject(id, ms)
	}
	type edit func(f *chainFixture, okr *moveOkr, budget *moveOkrBudget)
	for _, test := range []struct {
		name, reason string
		agreement    uint64
		edit         edit
	}{
		{"may start", GoalOK, 1, nil},
		{"any agreement", GoalOK, 0, nil},
		{"paused", GoalPaused, 1, func(_ *chainFixture, o *moveOkr, _ *moveOkrBudget) { o.State = 2 }},
		{"achieved", GoalFinished, 1, func(_ *chainFixture, o *moveOkr, _ *moveOkrBudget) { o.State = 3 }},
		{"archived", GoalFinished, 1, func(_ *chainFixture, o *moveOkr, _ *moveOkrBudget) { o.State = 4 }},
		{"approved again", GoalAgreement, 1, func(_ *chainFixture, o *moveOkr, _ *moveOkrBudget) { o.Agreement = 2 }},
		{"expired", GoalExpired, 1, func(_ *chainFixture, o *moveOkr, _ *moveOkrBudget) { o.Expiry = 1 }},
		{"Agent revoked", GoalAgentRevoked, 1, func(f *chainFixture, _ *moveOkr, _ *moveOkrBudget) { f.managed.Revoked = true }},
		{"Agent changed", GoalAgentRevoked, 1, func(f *chainFixture, _ *moveOkr, _ *moveOkrBudget) { f.managed.Version = 9 }},
		{"Host revoked", GoalHostRevoked, 1, func(f *chainFixture, _ *moveOkr, _ *moveOkrBudget) { f.member.Revoked = true }},
		{"budget used", GoalBudgetExhausted, 1, func(_ *chainFixture, _ *moveOkr, b *moveOkrBudget) { b.Spent = 100 }},
		{"rest in flight", GoalBudgetExhausted, 1, func(_ *chainFixture, _ *moveOkr, b *moveOkrBudget) { b.Spent, b.Reserved = 60, 40 }},
		{"draft", GoalUnassigned, 0, func(_ *chainFixture, o *moveOkr, _ *moveOkrBudget) { o.State, o.Managed, o.Membership = 0, nil, nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, okr, budget, binding := contractFixture(t)
			if test.edit != nil {
				test.edit(f, &okr, &budget)
			}
			f.sync(t)
			saveContractFixture(t, f, okr, budget, binding)
			clock(t, f, uint64(f.resolver.now().UnixMilli()))
			state, err := f.resolver.ReadGoalState(context.Background(), okr.ID.String(), test.agreement)
			if err != nil {
				t.Fatal(err)
			}
			if state.Reason != test.reason || state.Allowed != (test.reason == GoalOK) {
				t.Fatalf("got %+v", state)
			}
			if test.reason != GoalUnassigned && (state.ManagedAgent != f.managed.ID.String() || state.InstanceID != f.managed.Instance) {
				t.Fatalf("goal's Agent is not named: %+v", state)
			}
		})
	}
}

func TestGoalStateNeverAnswersFromAFailedOrTornRead(t *testing.T) {
	f, okr, budget, binding := contractFixture(t)
	saveContractFixture(t, f, okr, budget, binding)
	// No Clock: whether it expired is not known.
	if state, err := f.resolver.ReadGoalState(context.Background(), okr.ID.String(), 1); err == nil {
		t.Fatalf("answered without the time: %+v", state)
	}
	id := addressNumber(6)
	f.objects[id.String()] = clockObject(id, uint64(f.resolver.now().UnixMilli()))
	f.reads, f.changeOnRead = map[string]int{}, okr.ID.String()
	if state, err := f.resolver.ReadGoalState(context.Background(), okr.ID.String(), 1); err == nil {
		t.Fatalf("answered from a goal that changed meanwhile: %+v", state)
	}
	f.changeOnRead = ""
	_, err := f.resolver.ReadGoalState(context.Background(), addressNumber(99).String(), 1)
	if !IsGoalNotFound(err) {
		t.Fatalf("missing goal: %v", err)
	}
	if _, err := f.resolver.ReadGoalState(context.Background(), "0x1", 1); err == nil {
		t.Fatal("short ID accepted")
	}
}
