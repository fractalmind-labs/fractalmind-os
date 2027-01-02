# Who controls what

FractalMind aims to be infrastructure that no one owns. Today some parts are
still controlled by a few keys and accounts. This page lists them, so that you
can check each one instead of taking our word for it.

## Contract upgrades

Whoever holds a package's `UpgradeCap` can publish a new version of it. This is
the strongest power in the system: a new version can change rules that existing
organizations depend on.

These are the current testnet packages (v0.2):

| Package | UpgradeCap |
|---------|-----------|
| `protocol` | [`0x7305…a61a`](https://suiscan.xyz/testnet/object/0x7305b9d39263b6b9dcaaad9f099e85bcd1fcd24f94a1b72aa5a3b8492da6b61a) |
| `okr` | [`0x9cd3…88a3`](https://suiscan.xyz/testnet/object/0x9cd30b42c3ae0dbd25439e47e70ecea9deb3bc7fbc254cd0f7fc56b8431a88a3) |
| `direct-agent` | [`0x3e67…0ea2`](https://suiscan.xyz/testnet/object/0x3e67c90c2ce6457327bcfe9f990b675f114331cc1d3a4fb38ea804131c060ea2) |

- **Holder:** the packages were published by
  [`0x5874…1d91`](https://suiscan.xyz/testnet/account/0x5874b1e59a62fbee32732d97fe9cc012870adebaaea3f75c1915d7e4901f1d91).
  Open an UpgradeCap above and read *Owner* for the current holder; the chain is
  the authority, not this page.
- **Policy:** upgrades so far used Sui's default *compatible* policy. It allows
  new code behind existing functions, and does not allow changing existing type
  layouts or public function signatures. The policy can be tightened on chain,
  and never loosened again.
- **History:** every publish and upgrade is in the
  [deployment record](https://github.com/fractalmind-labs/fractalmind-os/blob/main/docs/product/evidence/v021-testnet-deployment.json).
- **What an upgrade cannot do:** earlier versions of a package stay on chain and
  can still be called, so an upgrade adds new behavior without removing the old.

The older v0.1 packages (`0x685d…df24`) and the
[envd package](https://github.com/fractalmind-labs/fractalmind-os/blob/main/runtime/fractalmind-envd/contracts/envd/Published.toml)
have their own UpgradeCaps. The one for v0.1 is not recorded in this repository.

There is no mainnet deployment. Before there is one, the
[safety gates](/roadmap/#safety-gates) require that no single key holds an
UpgradeCap.

## Shared objects

`ProtocolRegistry` and `IdentityRegistry` are shared by everyone. Neither has an
administrator: no function lets the publisher, or anyone else, edit another
person's organization or identity through them.

| Action | Who can do it |
|--------|---------------|
| Create an organization or an identity | Anyone |
| Create the identity registry of an older deployment | Anyone, once per deployment |
| Rename, describe, deactivate or hand over an organization | Holder of that organization's `OrgAdminCap`. An organization created in the app keeps its cap inside the owner's identity, and only the steps that identity offers can be used |
| Verify, complete or reject tasks; start, finalize, close and execute votes | The same organization's `OrgAdminCap` |
| Add or revoke devices, change recovery | A root device of that identity, or its recovery code |

Within one organization the admin has the last word, including over its votes.
[Issue #126](https://github.com/fractalmind-labs/fractalmind-os/issues/126)
tracks changing that.

## Deployment keys

The workflows that touch a chain run by hand from GitHub Actions and read their
key from a GitHub environment:

| Workflow | Environment | What the key can do |
|----------|-------------|---------------------|
| `Protocol: Deploy contracts` | `sui-testnet`, `sui-mainnet` | Publish packages, and upgrade those whose UpgradeCap it holds |
| `envd: Deploy contracts` | `sui-testnet`, `sui-mainnet` | The same, for the envd package |
| `Protocol: Rename organization`, `Protocol: Set agent profile`, `Protocol: KR4 verification` | `sui-testnet` | Act as the admin of the project's own test organization |

Anyone with write access to the repository can start them. Whether a run then
waits for a second person depends on the environment's protection rules, which
are repository settings and not visible in the code. See
[CI and releases](https://github.com/fractalmind-labs/fractalmind-os/blob/main/docs/ci.md)
for every workflow and secret, and the required setup.

## The repository

Merging needs the `CI result` check to pass. Repository administrators can merge
without it. How decisions are made is in
[GOVERNANCE.md](https://github.com/fractalmind-labs/fractalmind-os/blob/main/GOVERNANCE.md).

Forking needs no one's permission: the code is public, anyone can publish their
own copy of the contracts, and the app and SDK accept other package addresses.
