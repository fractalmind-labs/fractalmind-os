// The App's own reading of one GitHub check (#156). Public records only: no
// credential, no log download, GET requests to api.github.com alone. What it
// cannot read stays unverified; nothing here trusts a report.
import type { CiReport } from "./ci-report";

export const CI_METHOD = "github-rest-public.v1";
export type CiObservation = {
  state: "ok";
  readAtMs: number;
  /** The PR's newest commit now. */
  prHead: string;
  runHead: string;
  runInPr: boolean;
  latestAttempt: number;
  /** Failed jobs of the attempt the report names. */
  failed: { id: number; name: string; steps: { number: number; name: string }[] }[];
};
export type CiUnreadable = { state: "unreadable"; readAtMs: number; why: "no_access" | "rate_limited" | "unavailable" | "wrong_record" };
export type CiReading = CiObservation | CiUnreadable;
type Fetch = (url: string, init: RequestInit) => Promise<Response>;

class Unreadable extends Error {
  constructor(readonly why: CiUnreadable["why"]) {
    super(why);
  }
}
const API = "https://api.github.com/repos/";
async function get(fetcher: Fetch, path: string): Promise<any> {
  let r: Response;
  try {
    r = await fetcher(API + path, {
      method: "GET",
      headers: { Accept: "application/vnd.github+json" },
      credentials: "omit",
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(20_000),
    });
  } catch {
    throw new Unreadable("unavailable");
  }
  if (r.status === 429 || (r.status === 403 && r.headers.get("x-ratelimit-remaining") === "0")) throw new Unreadable("rate_limited");
  // GitHub answers 404 for a private repository.
  if ([401, 403, 404].includes(r.status)) throw new Unreadable("no_access");
  if (!r.ok) throw new Unreadable("unavailable");
  try {
    return await r.json();
  } catch {
    throw new Unreadable("unavailable");
  }
}
const same = (a: unknown, b: string) => typeof a === "string" && a.toLowerCase() === b.toLowerCase();

export async function readCi(id: CiReport["identity"], fetcher: Fetch = (u, i) => fetch(u, i), now = Date.now): Promise<CiReading> {
  try {
    const run = `${id.repository}/actions/runs/${id.runId}`;
    const [pull, latest, attempt, jobs] = await Promise.all([
      get(fetcher, `${id.repository}/pulls/${id.pullRequest}`),
      get(fetcher, run),
      get(fetcher, `${run}/attempts/${id.attempt}`),
      (async () => {
        const all: any[] = [];
        for (let page = 1; ; page++) {
          const r = await get(fetcher, `${run}/attempts/${id.attempt}/jobs?per_page=100&page=${page}`);
          if (!Array.isArray(r?.jobs) || page > 10) throw new Unreadable("wrong_record");
          all.push(...r.jobs);
          if (all.length >= r.total_count || !r.jobs.length) return all;
        }
      })(),
    ]);
    const head = pull?.head?.sha;
    if (
      pull?.number !== id.pullRequest ||
      !same(pull?.base?.repo?.full_name, id.repository) ||
      typeof head !== "string" ||
      latest?.id !== id.runId ||
      attempt?.id !== id.runId ||
      attempt?.run_attempt !== id.attempt ||
      !same(attempt?.repository?.full_name, id.repository) ||
      !Number.isSafeInteger(latest?.run_attempt) ||
      jobs.some((j) => j?.run_id !== id.runId || j?.run_attempt !== id.attempt)
    )
      throw new Unreadable("wrong_record");
    let runInPr = attempt.head_sha === head;
    if (!runInPr) {
      for (let page = 1; page <= 3 && !runInPr; page++) {
        const commits = await get(fetcher, `${id.repository}/pulls/${id.pullRequest}/commits?per_page=100&page=${page}`);
        if (!Array.isArray(commits)) throw new Unreadable("wrong_record");
        runInPr = commits.some((c) => c?.sha === attempt.head_sha);
        if (commits.length < 100) break;
      }
    }
    return {
      state: "ok",
      readAtMs: now(),
      prHead: head,
      runHead: String(attempt.head_sha),
      runInPr,
      latestAttempt: latest.run_attempt,
      failed: jobs
        .filter((j) => j.conclusion === "failure")
        .map((j) => ({
          id: j.id,
          name: String(j.name),
          steps: (Array.isArray(j.steps) ? j.steps : []).filter((s: any) => s?.conclusion === "failure").map((s: any) => ({ number: s.number, name: String(s.name) })),
        })),
    };
  } catch (e) {
    return { state: "unreadable", readAtMs: now(), why: e instanceof Unreadable ? e.why : "unavailable" };
  }
}
