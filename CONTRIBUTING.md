# Contributing

Thank you for helping. Issues and pull requests are welcome in English or
Chinese.

- **Bug:** open an issue with what you did, what happened and what you expected.
- **Larger idea:** open an issue titled `Proposal: …` first; see
  [GOVERNANCE.md](GOVERNANCE.md).
- **Security problem:** do not open an issue; see [SECURITY.md](SECURITY.md).

## Pull requests

1. Branch from `main` and keep the pull request to one subject.
2. Add or update tests, and update the documentation in the same pull request.
3. Run the checks for the part you changed:

   ```bash
   make test-go MODULE=<path>      # or test-python / test-node
   make vet MODULE=<path>
   make lint
   ```

   The [README](README.md#building-and-testing) lists the tools you need, and
   [docs/ci.md](docs/ci.md) what CI runs.
4. Say in the description what you checked and what you did not, for example
   "not run on a real device".

`CI result` must pass before a merge. Never commit keys, tokens, recovery codes
or real personal data, including in tests and screenshots.

Some directories have their own guide, which adds to this one:
[fractalbot](runtime/fractalbot/CONTRIBUTING.md),
[oh-my-code](workspace/oh-my-code/CONTRIBUTING.md) and the
[documentation site](docs/site/CONTRIBUTING.md).

## License

Contributions are made under the license of the directory they change: its own
`LICENSE` file if it has one, otherwise the [root license](LICENSE).
