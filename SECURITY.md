# Security policy

## Report a problem privately

Please do not open a public issue for a security problem.

Use **Report a vulnerability** on the repository's
[Security tab](https://github.com/fractalmind-labs/fractalmind-os/security).
Such a report is visible only to you and the repository's administrators. If the
button is not there, write to the address in
[fractalbot's security policy](runtime/fractalbot/SECURITY.md) and name the part
of the repository you mean.

Tell us what is affected, how to reproduce it and what an attacker could do. Do
not include anyone's real keys, recovery codes or data, and do not test on other
people's organizations.

We aim to answer within 48 hours and to say what happens next within 7 days. We
will credit you if you want that.

## What is covered

Everything in this repository, including:

- the Move contracts in `protocols/` and `runtime/fractalmind-envd/contracts/`,
  and their testnet deployments
- FractalMind App: identity, device keys, recovery and encryption
- envd, its relay and gateway, and remote desktop
- the agent runtimes, skills and GitHub workflows

Only the latest version on `main`, and the packages listed in
[Who controls what](docs/site/docs/protocol/control.md), get fixes. Contract
fixes ship as an upgrade. An upgrade does not remove the earlier package, so a
report about an earlier version is still useful if people can be harmed by it.
