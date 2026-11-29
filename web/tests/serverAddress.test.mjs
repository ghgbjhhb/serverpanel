import test from 'node:test';
import assert from 'node:assert/strict';
import { serverAddress } from '../src/utils/serverAddress.ts';

test('server address displays IPv6 when a node has no IPv4', () => {
  assert.equal(serverAddress({ ipv4: '', ipv6: '2001:db8::1' }), '2001:db8::1');
  assert.equal(serverAddress({ ipv4: '1.1.1.1', ipv6: '2001:db8::1' }), '1.1.1.1');
  assert.equal(serverAddress({ ipv4: null, ipv6: null }), '');
  assert.equal(serverAddress(undefined), '');
});
