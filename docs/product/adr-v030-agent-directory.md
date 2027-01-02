# ADR: one Agent asking another (directory, addressing and requests)

Issue #47. PRD §8.4.1, FR-43. Status: proposed, code in the same pull request.

## Decision

A person decides which Agent may ask which other Agent. Each such permission is one chain object, an **AgentLink**. The directory of an Agent is the set of its own links, read from the chain each time. Nothing an Agent says about itself enters it.

A new contract package, `contracts/collaboration`, holds links and requests. It only calls public functions of the core package, so the published core needs no upgrade.

| Question | Answer |
| --- | --- |
| Who may allow it? | A person's device with the approve action. |
| Who may ask? | An imported, controlled instance. Its Host signs, because the Host holds the key. |
| Who may be asked? | Only `bounded-process-v1`, where the Host enforces the limits. Observed instances and `agent-manager-v1` cannot be linked as the asked side. |
| What may be asked? | `ask`, `status`, `file.read`. An Agent cannot make another Agent write. |
| What is a role? | A word the person writes in the link, such as "reviewer". It holds between these two Agents only. |
| What limits it? | Paths (as a hash), calls per request, calls in total, an end date of at most 30 days. |
| What ends it? | Revoking or changing the link, recovering the identity, revoking or rejoining a Host, changing the instance or its directory. |

## How a request runs

1. `envd agents ask` on the asking Host sends the Coordinator a proof signed with the Host key. The Coordinator reads the chain and answers with one link and a selection record.
2. The asking Host reads that link from the chain itself. The Coordinator can suggest, and cannot send a question to somebody else.
3. The asking Host records an **AgentRequest** on the chain: link and version, both instances, action, call limit, how the Agent was chosen, and the hash of the text. The calls are set aside at once.
4. The Coordinator passes the text to the asked Host.
5. That Host reads the request and everything under it again, compares the text with the hash, and starts the request with its own transaction. A request starts once.
6. The bounded runtime answers. Before each tool call it reads the chain again, so a revocation stops it.
7. The Host records the outcome, the calls used and the hash of the answer. The asking Host compares the answer with that hash before it shows it.

An outcome nobody can confirm keeps its calls set aside, like a core run. A request that nobody started gives them back after it expires.

## Choosing and addressing

- **By role:** among this Agent's links with that role which allow the action and the calls, the one online with the most calls left, then the lowest ID. The answer lists everyone considered. The request records on the chain that it was chosen by role.
- **By instance:** exactly that one. If it is offline or unknown, the answer is "cannot be reached". Nobody else is asked, and no request is made.
- **Online** comes from signed Host observations at the Coordinator and is never stored. After a restart everyone is "unknown", not "offline". The entries themselves do not change, because they come from the chain.

## How this maps to what exists

- **PeerNode** (the network layer) says how to reach a machine. It gives no right to ask anything and is not read here.
- **RemoteCapability** is a device's own authority and binds every run to a person's device. An Agent has no device. Reusing it would mean giving a Host a device's capability, which could then be used for more than the link says. So a request between Agents has its own object, with the same states, the same five-minute limit and the same rule for unknown outcomes.
- **Standing permission (#43)** is a person talking to one Agent. It is not changed, and an Agent cannot use it.

The issue asks to extend #43 and reuse its run and approval. The states and the rules are reused. The objects are not, for the reason above. There is no approval step: what a link does not allow is refused, and the person can change the link.

## What is private and what is not

Links and requests are public chain objects. Anyone can see which instances are linked, the role text, the actions, the limits, the times and the outcomes. **Filtering the directory does not hide that.** It only keeps the Coordinator from adding anything to it.

- Do not write names or secrets in a role.
- The text of a question and of an answer is not on the chain. Their hashes are, with a random salt, so a short question cannot be guessed from its hash.
- The Coordinator sees the text in transit, as it does for signed commands today.
- For somebody without a link, "does not exist", "is only observed" and "you may not ask it" give the same answer.
- If role words should be private too, they can move into an encrypted product record (#26) later. The hash of the paths already shows nothing readable.

## Limits of this version

- The App has no screen for links yet. The SDK builds the transactions.
- Both Hosts must use the same Coordinator. Others show as unknown.
- Anyone who can run `envd` as the Host's user can ask for any Agent on that Host. The links a person signed are the limit.
- The answer's text is kept in memory for six minutes, so that a lost connection can fetch it again. After that only the hash remains.
- Hosts pay the network fee: one transaction for the asking Host and two for the asked one.
- No Agent of another organization can be found or asked. Work between organizations is #127.

## Configuration

```yaml
sui:
  collaboration_package_id: "0x…"
  collaboration_original_package_id: ""  # only after an upgrade of that package
  collaboration_registry_id: "0x…"       # created when the package is published
```

Without these, the relay and the answering side stay closed.

```sh
envd agents list -as 0x…
echo '{"file.read":["docs"]}' > boundary.json
envd agents ask -as 0x… -role reviewer -action file.read -boundary boundary.json -calls 1 \
  -message "Read the plan." -task '{"kind":"inspect_text_files","paths":["docs/plan.md"]}'
```
