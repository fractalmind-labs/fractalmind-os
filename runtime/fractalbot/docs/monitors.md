# Monitors

A monitor runs a cheap local command and wakes an agent only when its stdout
has something to report. Use it for “tell me when this condition changes.”
Use a schedule for planned work and a follow-up for one future reminder.

Monitors are opt-in because starting one runs a command. Add this to config
and restart the gateway:

```yaml
monitors: {enabled: true}
```

When disabled, the gateway does not create or lock the monitor directory or
token; the monitor API returns `503` until the feature is enabled.

The gateway creates an owner-only random token in `<dataDir>/monitors/.token`.
The CLI uses it automatically. The local API rejects browser `Origin` headers,
requires JSON for writes, and requires the bearer token even for reads. Child
processes receive only basic locale/home variables and the PATH captured by the
CLI; gateway secrets are never inherited. Output is redacted before storage or
delivery and is clearly marked as untrusted command output.

## Poll mode

Poll mode runs once immediately and then at the requested interval (minimum
10 seconds). Empty stdout is quiet; non-empty stdout wakes the agent. Repeated
output is deduplicated unless a cooldown asks for periodic reminders. A
cooldown suppresses every event (including changed output) until it expires,
and remains in effect even if a later check is quiet.
When nothing is wrong, a poll check must exit 0 with no output.

```sh
fractalbot monitor start --agent ops --name queue-high --every 5m \
  --prompt 'Check whether the worker pool needs scaling.' -- \
  sh -c 'if [ "$(queue-depth)" -gt 100 ]; then echo "queue depth is high"; fi'
```

`--quiet 23:00-08:00` prevents poll commands from running during that window.
`--timeout` defaults to 60 seconds and kills the whole process group when it
expires. Monitors expire after 30 days by default; `--expires 0` keeps one
until it is stopped.

## Stream mode

Stream mode treats each stdout line from one long-running process as an event.
Lines arriving within one second of the first buffered line are delivered
together. During quiet hours or an event cooldown they are buffered (newest
200 lines / 4 KiB are retained); a delivery states how many lines were dropped.
A stream exit sends one final notice and marks the monitor exited. Active
streams restart after a gateway restart, so events that occur while the gateway
is down are lost. After a crash, the gateway reaps an orphaned stream only when
its persisted PID and process-start time both still match. Failed stream
launches back off from 5 seconds to 5 minutes.

```sh
fractalbot monitor start --agent ops --name app-log --stream \
  --quiet 23:00-08:00 --prompt 'Investigate the new log lines.' -- \
  tail -F /var/log/myapp/errors.log
```

Use `list`, `show`, `pause`, `resume`, and `stop` to manage a monitor. A
runaway guard pauses one after more than 12 deliveries in an hour; resume it
only after checking the condition. Resume clears that monitor's rolling
delivery/failure counters and still observes the 20-active-monitor agent
limit. `list` intentionally returns only summaries; use `show` for command,
output, and run history. MCP exposes listing and stopping, never starting, so
sandboxed MCP clients cannot gain command execution.
