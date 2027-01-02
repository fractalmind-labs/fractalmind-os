import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { abilityLines, runtimeAbility, RUNTIMES } from "../src/runtime-abilities";
import { importRuntime } from "../src/agent-batch-import";
import type { DiscoveredInstance } from "../src/agent-discovery";

const zh = (a: string) => a;
const en = (_: string, b: string) => b;
const text = (runtime: string, confirmed = true) => abilityLines(runtime, confirmed, zh).map((l) => l.text).join("\n");

test("the App shows exactly what envd declares", () => {
  const here = readFileSync(new URL("../src/runtimes.json", import.meta.url), "utf8");
  const envd = readFileSync(new URL("../../../runtime/fractalmind-envd/internal/agent/runtimes.json", import.meta.url), "utf8");
  assert.equal(here, envd);
});

test("an Agent whose tools are not checked is never described as limited", () => {
  for (const runtime of RUNTIMES) {
    const a = runtimeAbility(runtime)!;
    const limited = a.checkpoint === "each_tool";
    assert.equal(text(runtime).includes("每次调用工具前"), limited, runtime);
    assert.equal(text(runtime).includes("没有安全检查点"), !limited, runtime);
    for (const line of abilityLines(runtime, true, en)) assert.ok(line.text && !line.text.includes("undefined"), runtime);
  }
});

test("an unknown kind can do nothing, and one that was not taken over can only be watched", () => {
  for (const runtime of ["some-new-agent-v1", "toString", ""]) {
    assert.equal(runtimeAbility(runtime), null);
    assert.ok(text(runtime).includes("什么都不能做"));
  }
  const watched = abilityLines("bounded-process-v1", false, zh);
  assert.equal(watched.length, 2);
  assert.ok(watched[1].text.includes("只能观察"));
});

test("every kind the App can import is declared, and control is confirmed only where it exists", () => {
  const found = [{ runtime: "bounded-process-v1" }, { runtime: "tmux-observe" }, { runtime: "tmux-observe", agent: { name: "main" } }] as unknown as DiscoveredInstance[];
  for (const choice of found.map(importRuntime)) {
    const a = runtimeAbility(choice.runtime);
    assert.ok(a, choice.runtime);
    if (choice.controlConfirmed) assert.notEqual(a.control, "none", choice.runtime);
  }
});
