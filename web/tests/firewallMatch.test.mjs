import test from "node:test";
import assert from "node:assert/strict";
import { firewallRuleSynced, firewallLiveCovered } from "../src/utils/firewallMatch.ts";

const desired = {enabled:true, action:"allow", protocol:"tcp", source:"any", port_start:80, port_end:80};
const live = {action:"allow", protocol:"tcp", source:"Anywhere", port:"80"};
test("each firewall row is matched separately", () => {
  assert.equal(firewallRuleSynced(desired, [live]), true);
  assert.equal(firewallRuleSynced({...desired, port_start:443, port_end:443}, [live]), false);
  assert.equal(firewallRuleSynced({...desired, port_end:90}, [live]), false);
  assert.equal(firewallRuleSynced({...desired, source:"192.0.2.1"}, [live]), false);
  assert.equal(firewallRuleSynced({...desired, protocol:"icmp"}, [live]), false);
  assert.equal(firewallRuleSynced(desired, [{...live, action:"limit"}]), false);
  assert.equal(firewallLiveCovered(live,[{...desired, enabled:false}]), false);
  assert.equal(firewallLiveCovered({...live, port:"80:90"},[desired]), false);
});
test("combined TCP and UDP rule requires both protocols", () => {
  const row = {...desired, protocol:"tcp/udp"};
  assert.equal(firewallRuleSynced(row,[live]), false);
  assert.equal(firewallRuleSynced(row,[live,{...live, protocol:"udp"}]), true);
});

test("IPv6 subnet is not equivalent to an individual address", () => {
  const row = {...desired, source:"2001:db8::/32"};
  assert.equal(firewallRuleSynced(row,[{...live,source:"2001:db8::"}]),false);
  assert.equal(firewallRuleSynced({...row,source:"2001:db8::1/128"},[{...live,source:"2001:db8::1"}]),true);
});