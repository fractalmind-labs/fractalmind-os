# Governance

How decisions about this project are made today. This is a description, not a
promise of how it will stay: change it with a pull request like anything else.

Governance of organizations *on* the protocol is a different subject; see
[Protocol overview](docs/site/docs/protocol/overview.md).

## Roles

- **Contributors** open issues and pull requests. No agreement or membership is
  needed.
- **Maintainers** have write access: they review, merge and start release
  workflows. The owners of the `fractalmind-labs` GitHub organization add and
  remove them.
- **Administrators** are maintainers who also control repository settings,
  secrets and environments.

Contract upgrades need a key as well as a role. The keys, and who holds them, are
listed in [Who controls what](docs/site/docs/protocol/control.md).

## How a change is decided

1. **Small changes** go straight to a pull request.
2. **Larger changes** start as an issue titled `Proposal: …` that states the
   problem, the proposal, acceptance criteria and what is out of scope. Anything
   that changes contracts, permissions, keys, data formats or this file counts
   as larger.
3. Discussion happens on the issue. A maintainer records the decision there
   before the work is merged.
4. Maintainers look for agreement. Where there is none, the organization owners
   decide and give the reason on the issue.

Every pull request must pass `CI result`.

## Steps that need explicit approval

Publishing packages, anything on mainnet, moving production credentials and
deleting historical code each need approval on the record, separate from the
merge. The list is in the roadmap's
[Safety Gates](docs/site/docs/roadmap/index.md#safety-gates).

## What is not settled

- There is no published list of maintainers and no rule for becoming one beyond
  the above.
- Contract upgrade authority is not yet shared between several people.

[Issue #129](https://github.com/fractalmind-labs/fractalmind-os/issues/129)
tracks both.
