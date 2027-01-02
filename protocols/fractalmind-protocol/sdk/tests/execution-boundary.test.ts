import test from 'node:test';
import assert from 'node:assert/strict';
import { executionBoundaryHash } from '../src/execution-boundary.js';
const hex = (paths: Record<string, string[]>) => Buffer.from(executionBoundaryHash(paths)).toString('hex');
test('approved boundary matches independent BCS/SHA-256 and Go vector', () => {
  assert.equal(hex({ 'file.write': ['.'], 'file.read': ['.'] }), '23ff5a9204bd4625deb00c95ab445ba3b5a49dba9c378e4be22532c52eedef8d');
  assert.equal(hex({ 'file.read': ['𐀀', '\ue000'] }), hex({ 'file.read': ['\ue000', '𐀀'] }));
  assert.equal(hex({ 'ci.read': ['github.com/fractalmind-labs/fractalmind-os'] }), '700c2323d8206e9a5d63761753bda6ede939b4df39b73cacab74fdcfd2593fba');
  assert.equal(hex({ 'repair.patch': ['github.com/fractalmind-labs/fractalmind-os@19b23a51db4e1d1058e9a134d4665935c9a7394f/runtime/fractalbot'] }), 'c6035f8dacc3eae7f0f8b60f9f567daf7a881afea26087ee2791278a6fb99fe4');
  assert.equal(hex({ 'repair.review': ['github.com/fractalmind-labs/fractalmind-os@19b23a51db4e1d1058e9a134d4665935c9a7394f/runtime/fractalbot'] }), 'c3fef145ec1f87ac93cc534eca115b47aac1601d6b7f7d7048a16e779fcbfe71');
  assert.notEqual(hex({ 'file.read': ['.'] }), hex({ 'file.read': ['private'] }));
});
const sha = 'a'.repeat(40);
test('ambiguous, empty and unsupported file boundaries fail before signing', () => {
  for (const paths of [{}, { 'shell.exec': ['.'] }, { 'file.read': [] }, { 'file.read': ['.', '.'] }, { 'file.read': ['\ud800'] }, { 'ci.read': ['.'] }, { 'ci.read': ['github.com/a/..'] }, { 'ci.read': ['github.com/a/b/c'] }, { 'ci.read': ['github.com/a/b'], 'file.write': ['.'] }, ...['x', 'github.com/a/b', 'github.com/a/b@main/x', `github.com/a/b@${sha}`, `github.com/a/b@${sha}/`, `github.com/a/..@${sha}/x`, `github.com/a/b@${sha}/../x`, `github.com/a/b@${sha}/x//y`, `github.com/a/b@${sha}/x/.`, `github.com/a/b@${sha}/x\ny`].map((x) => ({ 'repair.patch': [x] })), { 'repair.patch': [`github.com/a/b@${sha}/x`], 'file.write': ['.'] }, { 'repair.patch': [`github.com/a/b@${sha}/x`], 'repair.review': [`github.com/a/b@${sha}/x`] }, { 'repair.review': ['.'] }]) assert.throws(() => executionBoundaryHash(paths));
});
