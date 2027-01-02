# Waiting for a CI run

`ci-wait` lets an agent stop and be woken once, for the same task, when a GitHub Actions run has ended. Waiting calls no model: the gateway looks at the run itself.

Use a [schedule](heartbeat.md) for regular work, a follow-up for one future time and a [monitor](monitors.md) for any other condition.

## Set up

```yaml
ciWait:
  envd: ~/bin/fractalmind-envd
  envdConfig: ~/.fractalmind/sentinel.yaml
  githubToken: secret:github-read   # optional; private repositories need it
  every: 3m                         # optional, 1m to 1h
```

`envd` is required. Before every wakeup the gateway runs `fractalmind-envd goal-check`, which reads the goal from the chain. It uses no key and changes nothing. Without an answer nobody is woken.

The token needs only read access to Actions and pull requests. Without one, GitHub allows 60 requests an hour, which is enough for about three waits on public repositories.

## Three different things

| You want | Use |
| --- | --- |
| The same task to go on when this run ends | `ci-wait add` |
| To tell the agent something while it works | An instruction on the goal's page in the App |
| A new task from a later failure on another commit | `--candidates-for <PR>` lists them; you start one yourself |

## Commands

```sh
fractalbot ci-wait preview --agent dev --goal 0x… --agreement 2 \
  --run https://github.com/owner/repo/actions/runs/123 \
  --prompt 'If it failed, find the first failing step. Change nothing.'
fractalbot ci-wait add …same options… --expires 24h --wakes 1
fractalbot ci-wait list
fractalbot ci-wait stop --id <id>
fractalbot ci-wait retry --id <id> --attempt 1
```

`preview` reads the run and the goal and says what the wait would do. `add` makes the same checks. Each wait names one repository, run, goal, agreement and agent. It ends after at most 30 days and 10 wakeups.

`list` shows the last check, why a wakeup is deferred, how many are left, each event and its outcome, and what the agent reported.

## One attempt, one wakeup

- An event is one attempt of one run. However often or by whatever way it is noticed, it is handled once. A rerun is another attempt and uses another of the chosen wakeups.
- `fractalbot ci-wait event --run <URL>` tells the gateway to look now. It is only a hint: the result is always read from GitHub. The timer finds the same end without it.
- If a rerun starts before the agent could be told, the old result is dropped and the wait goes on.
- The message to the agent holds the goal, the run's address, the commit and GitHub's one-word result. It holds no text from the repository or the log.

## When nobody is woken

| Situation | What happens |
| --- | --- |
| The agent is busy, or it is not known whether it is | Deferred, tried again each minute. Nothing enters a running turn |
| The agent is stopped | The same, until someone starts it |
| GitHub or the chain does not answer | Deferred, with longer pauses. GitHub's limits are kept |
| The goal is paused, finished, expired, approved again, given to another agent, or its agent or Host was revoked, or its budget is used | The wait stops for good |
| The time you chose is over, or you stopped it | The wait ends |

A goal is checked again right before the message leaves. An agent that runs under `agent-manager` keeps to no limit by itself, so a pause after that moment does not stop it.

## Failures

A delivery that failed, or that was under way when the gateway stopped, is not sent again by itself, because the agent may have received it. `list` shows it as `failed` or `uncertain`. Look at the agent, then use `retry`. If the agent reports back, an uncertain delivery counts as delivered.

## What it cost

The agent reports one result for each wakeup, and its token use when its tool shows it. Nothing reported is unknown, not zero. Each number is the agent's own claim.

Waits are kept in `<dataDir>/ci-waits/`. The local API is `/api/v1/ci-waits`. It answers only this computer and refuses web pages.
