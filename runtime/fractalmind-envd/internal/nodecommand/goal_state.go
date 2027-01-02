package nodecommand

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
)

// Why new work for a goal may not start now.
const (
	GoalOK              = ""
	GoalUnassigned      = "unassigned"
	GoalPaused          = "paused"
	GoalFinished        = "finished"
	GoalAgreement       = "agreement_changed"
	GoalExpired         = "expired"
	GoalAgentRevoked    = "agent_revoked"
	GoalHostRevoked     = "host_revoked"
	GoalBudgetExhausted = "budget_exhausted"
)

// GoalState is what the chain says about one goal at one moment. It is a read:
// it reserves nothing and is no permission to run a command.
type GoalState struct {
	ID               string       `json:"okr"`
	OrganizationID   string       `json:"organization"`
	AgreementVersion Uint64String `json:"agreement_version"`
	// Reason is one of the Goal constants; empty when new work may start.
	Reason       string       `json:"reason"`
	Allowed      bool         `json:"allowed"`
	ManagedAgent string       `json:"managed_agent,omitempty"`
	InstanceID   string       `json:"instance_id,omitempty"`
	Runtime      string       `json:"runtime,omitempty"`
	HostAddress  string       `json:"host_address,omitempty"`
	BudgetAsset  string       `json:"budget_asset,omitempty"`
	Limit        Uint64String `json:"budget_limit"`
	Spent        Uint64String `json:"budget_spent"`
	Reserved     Uint64String `json:"budget_reserved"`
	ExpiresAtMS  int64        `json:"expires_at_ms"`
	CheckedAtMS  int64        `json:"checked_at_ms"`
}

// ReadGoalState reports whether new work under one agreement of a goal may
// start. Any failed or torn read is an error, never an answer. agreement zero
// accepts the current one, for looking at a goal before choosing it.
func (s *ChainAuthorityResolver) ReadGoalState(ctx context.Context, id string, agreement uint64) (GoalState, error) {
	addr, err := chainAddress(id)
	if err != nil || addr.String() != id {
		return GoalState{}, fmt.Errorf("goal ID must be canonical")
	}
	r := &chainRead{resolver: s, versions: map[string]uint64{}}
	var head moveOkr
	if err := r.object(ctx, id, "okr::Okr", &head); err != nil {
		return GoalState{}, err
	}
	now, err := s.ChainTime(ctx)
	if err != nil {
		return GoalState{}, err
	}
	if head.State > 4 || head.Version == 0 || head.Expiry > math.MaxInt64 {
		return GoalState{}, fmt.Errorf("invalid OKR layout")
	}
	out := GoalState{ID: id, OrganizationID: head.Org.String(), AgreementVersion: Uint64String(head.Agreement), BudgetAsset: head.Asset, Limit: Uint64String(head.Limit), ExpiresAtMS: int64(head.Expiry), CheckedAtMS: now}
	done := func(reason string) (GoalState, error) {
		if _, err := r.versionPin(ctx, reject(CodeAuthorityStale, "goal changed while it was read", nil)); err != nil {
			return GoalState{}, err
		}
		out.Reason, out.Allowed = reason, reason == GoalOK
		return out, nil
	}
	if head.State == 0 || len(head.Managed) == 0 {
		return done(GoalUnassigned)
	}
	okr, budget, err := r.okr(ctx, &moveContractBinding{Contract: addr})
	if err != nil {
		return GoalState{}, err
	}
	out.Spent, out.Reserved = Uint64String(budget.Spent), Uint64String(budget.Reserved)
	var managed moveManaged
	var member moveMembership
	if err := r.object(ctx, okr.Managed[0].String(), "host::ManagedAgent", &managed); err != nil {
		return GoalState{}, err
	}
	if err := r.object(ctx, okr.Membership[0].String(), "host::HostMembership", &member); err != nil {
		return GoalState{}, err
	}
	if managed.Org != okr.Org || member.Org != okr.Org || managed.Membership != member.ID || managed.Host != member.Host {
		return GoalState{}, fmt.Errorf("goal, Agent and Host do not belong together")
	}
	out.ManagedAgent, out.InstanceID, out.Runtime, out.HostAddress = managed.ID.String(), managed.Instance, managed.Runtime, member.Host.String()
	switch {
	case okr.State >= 3:
		return done(GoalFinished)
	case agreement != 0 && okr.Agreement != agreement:
		return done(GoalAgreement)
	case okr.State == 2:
		return done(GoalPaused)
	case uint64(now) >= okr.Expiry:
		return done(GoalExpired)
	case managed.Revoked || managed.Version != okr.ManagedVersion || hex.EncodeToString(managed.Workspace) != hex.EncodeToString(okr.Workspace):
		return done(GoalAgentRevoked)
	case member.Revoked || member.Version != okr.MembershipVersion || uint64(now) >= member.Expiry:
		return done(GoalHostRevoked)
	case budget.Spent+budget.Reserved >= okr.Limit:
		return done(GoalBudgetExhausted)
	}
	return done(GoalOK)
}

// IsGoalNotFound tells a wrong ID from a failed read.
func IsGoalNotFound(err error) bool { return errors.Is(err, ErrChainObjectNotFound) }
