/** A second opinion between two organizations, on a real local chain (#166).
 *
 * Uses the fixed cases of experiments/second-opinion. A sends B only the view
 * those rules allow. B's answer comes from the study's fixed rule, not from a
 * model or a person, so this tries the protocol and its cost, not anyone's
 * judgement.
 *
 *   node --import tsx scripts/second-opinion-localnet.ts \
 *     "$(python3 scripts/prepare-localnet-package.py --product-packages)" report.json
 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { writeFile } from 'node:fs/promises';
import { resolve } from 'node:path';
import { requestSuiFromFaucetV2 } from '@mysten/sui/faucet';
import { Ed25519Keypair } from '@mysten/sui/keypairs/ed25519';
import { bytesToHex, checkDelegationDocument, createDeviceEncryptionKeys, delegationHash, delegationOutcome, DELEGATION_STATES } from '../src/index.js';
import type { DelegationDocument, DelegationReason, DelegationResult, DelegationTerms } from '../src/index.js';
import { api, by, checks, collaboration, core, created, execute, identityRegistryId, output, protocol, reason, rows, salt, sdk, stranger, version, type Side } from './localnet-kit.js';

const study = resolve('../../../experiments/second-opinion/study.py');
const ask = (...args: string[]) => execFileSync('python3', [study, ...args], { encoding: 'utf8' }).trim();
interface Answer { verdict: 'located' | 'insufficient' | 'outdated'; job: string; step: string | null; lines: string[]; cause_proven: boolean }
const view = (id: string) => JSON.stringify(JSON.parse(ask('view', id, 'outside')));
const answer = (id: string, path: 'inside' | 'outside'): Answer => JSON.parse(ask('answer', id, path));
const sha = (text: string) => createHash('sha256').update(text).digest('hex');

/** Everything one side has of one delegation. B's holds only what was sent. */
interface Receipt { side: 'A' | 'B'; documents: { name: string; sha256: string; bytes: number }[]; transactions: string[]; gasMist: bigint }
class Exchange {
  readonly a: Receipt = { side: 'A', documents: [], transactions: [], gasMist: 0n };
  readonly b: Receipt = { side: 'B', documents: [], transactions: [], gasMist: 0n };
  readonly started = Date.now();
  handovers = 0;
  sharedBytes = 0;
  id = '';
  at = 1;
  constructor(readonly kase: string, readonly A: Side, readonly B: Side) {}
  /** A document changes hands. Both keep it; the chain gets only its hash. */
  private give(name: string, text: string, from: Receipt) {
    const row = { name, sha256: sha(text), bytes: Buffer.byteLength(text) };
    this.a.documents.push(row);
    this.b.documents.push(row);
    this.handovers++;
    if (from.side === 'A') this.sharedBytes += row.bytes;
  }
  private doc(name: string, document: DelegationDocument, from: Receipt) { this.give(name, JSON.stringify(checkDelegationDocument(document)), from); }
  private async send(receipt: Receipt, label: string, tx: Parameters<typeof execute>[1], abort?: number) {
    const signer = (receipt.side === 'A' ? this.A : this.B).device;
    const data = await execute(`${this.kase}: ${label}`, tx, signer, abort);
    receipt.transactions.push(data.digest);
    receipt.gasMist += BigInt(String(rows.at(-1)!.gasMist));
    if (abort === undefined) this.at++;
    return data;
  }
  async offer(shared: string) {
    const terms: DelegationTerms = {
      schema: 'fractalmind.delegation-terms.v1', goal: 'Second opinion: which step failed, and is that shown?',
      acceptance: ['Names the failing job and step', 'Quotes the log lines that show it', 'Is about the newest version'],
      shared: [{ name: 'view.json', sha256: sha(shared), bytes: Buffer.byteLength(shared) }], salt: salt(),
    };
    const data = await this.send(this.a, 'A offers', api.offer({ ...this.A, toOrganizationId: this.B.organizationId, terms, budgetAsset: 'TOOL_CALLS', budgetLimit: 100, expiresAtMs: Date.now() + 3_600_000 }));
    this.id = created(data, '::delegation::Delegation');
    this.at = 1;
    this.doc('terms.json', terms, this.a);
    this.give('view.json', shared, this.a);
    // B checks that it holds exactly what the terms name.
    assert.deepEqual([...delegationHash(terms)], (await api.get(this.id)).terms_hash);
    assert.equal(this.b.documents.at(-1)!.sha256, terms.shared[0].sha256);
    return terms;
  }
  accept(terms: DelegationTerms) { return this.send(this.b, 'B accepts', api.accept({ ...by(this.B, this.id, this.at), terms })); }
  async decline(why: DelegationReason) { await this.send(this.b, 'B declines', api.decline({ ...by(this.B, this.id, this.at), reason: why })); this.doc('reason.json', why, this.b); }
  async submit(terms: DelegationTerms, said: Answer, round: number, abort?: number) {
    const met = { job: said.verdict !== 'insufficient' && !!said.step, lines: said.lines.length > 0, current: said.verdict !== 'outdated' };
    const result: DelegationResult = {
      schema: 'fractalmind.delegation-result.v1', terms_sha256: bytesToHex(delegationHash(terms)), round, summary: `${said.verdict}: ${said.job} › ${said.step}`,
      items: [{ result: met.job ? 'met' : 'not_met', detail: `${said.job} › ${said.step}` }, { result: met.lines ? 'met' : 'not_met', detail: said.lines.join('\n').slice(0, 1000) || 'No line was quoted.' }, { result: met.current ? 'met' : 'not_met', detail: met.current ? 'The version that was shared is the newest one named.' : 'A newer version is named in what was shared.' }],
      evidence: [], parts: [], salt: salt(),
    };
    await this.send(this.b, 'B submits', api.submit({ ...by(this.B, this.id, this.at), terms, result, spent: 1 }), abort);
    if (abort === undefined) this.doc('result.json', result, this.b);
    return result;
  }
  async say(what: 'sendBack' | 'reject' | 'revoke', text: string) {
    const why = reason(text);
    await this.send(this.a, { sendBack: 'A sends it back', reject: 'A rejects', revoke: 'A revokes' }[what], api[what]({ ...by(this.A, this.id, this.at), reason: why }));
    this.doc('reason.json', why, this.a);
  }
  verify(result: DelegationResult, abort?: number) { return this.send(this.a, 'A verifies', api.verify({ ...by(this.A, this.id, this.at), result }), abort); }
  async done(terms: DelegationTerms, want: (typeof DELEGATION_STATES)[number]) {
    const object = await api.get(this.id);
    assert.equal(DELEGATION_STATES[object.state], want);
    // Nothing that was sent can be read from the chain.
    const raw = Buffer.from((await core.getObject({ objectId: this.id, include: { content: true } })).object.content!).toString('latin1');
    for (const secret of [terms.goal, 'view.json', 'fractalmind-labs']) assert.ok(!raw.includes(secret));
    const show = (r: Receipt) => ({ documents: r.documents, transactions: r.transactions, gasMist: String(r.gasMist) });
    table.push({ case: this.kase, delegation: this.id, state: want, outcome: object.outcome === 1 ? 'complete' : object.outcome === 2 ? 'incomplete' : 'none', round: Number(object.round), handovers: this.handovers, sharedBytes: this.sharedBytes, seconds: Math.round((Date.now() - this.started) / 100) / 10, A: show(this.a), B: show(this.b) });
  }
}
const table: Record<string, unknown>[] = [];

const A = await stranger('A'), B = await stranger('B');

// S1: the first package has no log. B says so, and A shares again with it.
{
  const bare = new Exchange('S1 without its log', A, B), cut = JSON.stringify({ ...JSON.parse(view('S1')), log: null });
  const terms = await bare.offer(cut);
  await bare.decline(reason('There is no log in what was shared, so nothing can be shown.'));
  await bare.done(terms, 'declined');
  const full = new Exchange('S1 with its log', A, B), t = await full.offer(view('S1'));
  await full.accept(t);
  const result = await full.submit(t, answer('S1', 'outside'), 1);
  assert.equal(delegationOutcome(t, result), 'complete');
  await full.verify(result);
  await full.done(t, 'verified');
}
// S2: B's first answer differs from A's own reviewer. A person of A sends it
// back with the difference; the second answer agrees.
{
  const x = new Exchange('S2 with two opinions', A, B), t = await x.offer(view('S2')), own = answer('S2', 'inside'), first = { ...answer('S2', 'outside'), step: 'Set up job' };
  await x.accept(t);
  const wrong = await x.submit(t, first, 1);
  assert.notEqual(first.step, own.step);
  await x.say('sendBack', `Our reviewer names "${own.step}". Please check again or say why not.`);
  const second = answer('S2', 'outside'), right = await x.submit(t, second, 2);
  assert.equal(second.step, own.step);
  // The first answer cannot stand in for the second one.
  await x.verify(wrong, 9829);
  await x.verify(right);
  await x.done(t, 'verified');
  checks.push('S2: two opinions differed; only A\'s person could take one, and only the newer');
}
// S4: no log exists any more. B hands in what it can, as incomplete, and A
// does not take it for a diagnosis.
{
  const x = new Exchange('S4 whose log is gone', A, B), t = await x.offer(view('S4'));
  await x.accept(t);
  const result = await x.submit(t, answer('S4', 'outside'), 1);
  assert.equal(delegationOutcome(t, result), 'incomplete');
  await x.say('reject', 'Not enough to act on. We will run the check again.');
  await x.done(t, 'rejected');
}
// S6 and S3 are two attempts of one run. A revokes the old one; B's finished
// work on it can no longer be handed in, and the new attempt starts afresh.
{
  const old = new Exchange('S6 after a newer attempt', A, B), t = await old.offer(view('S6'));
  await old.accept(t);
  await old.say('revoke', 'The check was run again.');
  await old.submit(t, answer('S6', 'outside'), 1, 9825);
  await old.done(t, 'revoked');
  const now = new Exchange('S3 the newer attempt', A, B), t2 = await now.offer(view('S3'));
  await now.accept(t2);
  const result = await now.submit(t2, answer('S3', 'outside'), 1);
  await now.verify(result);
  await now.done(t2, 'verified');
}
// S7: the commit moved on and A did not notice. B's result says so.
{
  const x = new Exchange('S7 about an older commit', A, B), t = await x.offer(view('S7'));
  await x.accept(t);
  const said = answer('S7', 'outside'), result = await x.submit(t, said, 1);
  assert.equal(said.verdict, 'outdated');
  assert.equal(delegationOutcome(t, result), 'incomplete');
  await x.say('reject', 'The commit moved on.');
  await x.done(t, 'rejected');
}
// S5: A's device loses its right before the decision. It can decide nothing;
// another device of the same person can.
{
  const phone = Ed25519Keypair.generate();
  await requestSuiFromFaucetV2({ host: process.env.FM_LOCALNET_FAUCET ?? 'http://127.0.0.1:29123', recipient: phone.toSuiAddress() });
  const added = await execute('A adds another device', sdk.identity.addRootDevice({ identityRegistryId, humanId: A.humanId, grantId: A.grantId, device: phone.toSuiAddress(), deviceEncryptionKey: createDeviceEncryptionKeys().publicKey, encryptedDeviceKeys: randomBytes(64), expiresAtMs: Date.now() + 86_400_000 }), A.device);
  const other: Side = { ...A, device: phone, grantId: created(added, '::identity::DeviceGrant') };
  const x = new Exchange('S5 when A loses a device', A, B), t = await x.offer(view('S5'));
  await x.accept(t);
  const result = await x.submit(t, answer('S5', 'outside'), 1);
  await execute('A revokes the first device', sdk.identity.revokeDevice({ humanId: A.humanId, grantId: other.grantId, targetGrantId: A.grantId }), phone);
  await x.verify(result, 9003);
  const later = new Exchange('S5 from the other device', other, B);
  Object.assign(later, { id: x.id, at: x.at, handovers: x.handovers, sharedBytes: x.sharedBytes, started: x.started, a: x.a, b: x.b });
  await later.say('reject', 'The log is gone, so there is nothing to confirm.');
  await later.done(t, 'rejected');
  checks.push('S5: the revoked device decided nothing; another device of the same person did');
}

for (const want of ['verified', 'rejected', 'revoked', 'declined']) assert.ok(table.some(row => row.state === want), want);
checks.push('Verified, rejected, revoked and declined are all covered');
const allowed = ['terms.json', 'view.json', 'result.json', 'reason.json'];
assert.ok(table.every(row => (row.B as { documents: { name: string }[] }).documents.every(d => allowed.includes(d.name))));
checks.push('B holds the terms, the listed view, its own results and the reasons, and nothing else');
await writeFile(output, JSON.stringify({
  schema: 'fractalmind.second-opinion-localnet.v1', network: 'localnet', chain: await core.getChainIdentifier(), sui: version(),
  what: 'A protocol trial. B\'s answers come from a fixed rule, not from a model or a person, and no time of a person was measured.',
  cases: ask('freeze'), packageId: protocol.packageId, collaborationPackageId: collaboration.packageId, checks, table, transactions: rows, privateKeysInReport: false,
}, null, 1) + '\n');
console.log(JSON.stringify({ complete: true, transactions: rows.length, checks }, null, 1));
process.exit(0);
