import type { FirewallRule, FirewallLiveRule } from "../types";

function action(value: string): string {
  return ({ accept: "allow", drop: "deny", reject: "deny" } as Record<string, string>)[value] || value;
}

function source(value: string): string {
  const s = value.trim().toLowerCase();
  if (["", "any", "*", "anywhere", "0.0.0.0/0"].includes(s)) return "any";
  if (s === "anywhere (v6)") return "::/0";
  return s.includes(":") ? s.replace(/\/128$/, "") : s.replace(/\/32$/, "");
}

export function firewallRuleMatches(row: FirewallRule, actual: FirewallLiveRule, protocol: string): boolean {
  if (!row.enabled || action(row.action) !== action(actual.action)) return false;
  if (source(row.source || "") !== source(actual.source || "")) return false;
  if (!actual.protocol.toLowerCase().split("/").includes(protocol)) return false;
  if (protocol === "icmp") return true;
  const ports = (actual.port || "").trim();
  const range = /^(\d+)(?:[:-](\d+))?$/.exec(ports);
  return !!range && Number(range[1]) === row.port_start && Number(range[2] || range[1]) === (row.port_end || row.port_start);
}

export function firewallRuleSynced(row: FirewallRule, actual: FirewallLiveRule[]): boolean {
  const protocols = row.protocol.split("/");
  return protocols.every(protocol => actual.some(rule => firewallRuleMatches(row, rule, protocol)));
}

export function firewallLiveCovered(actual: FirewallLiveRule, desired: FirewallRule[]): boolean {
  return actual.protocol.toLowerCase().split("/").every(protocol =>
    desired.some(row => row.protocol.split("/").includes(protocol) && firewallRuleMatches(row, actual, protocol)));
}
