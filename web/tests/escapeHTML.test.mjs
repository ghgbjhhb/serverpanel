import test from "node:test";
import assert from "node:assert/strict";
import { escapeHTML } from "../src/utils/escapeHTML.ts";

test("HTML tooltip content escapes untrusted server names", () => {
  assert.equal(escapeHTML('<img src=x onerror="alert(1)">'),
    '&lt;img src=x onerror=&quot;alert(1)&quot;&gt;');
  assert.equal(escapeHTML("A&B's <node>"), "A&amp;B&#39;s &lt;node&gt;");
  assert.equal(escapeHTML(null), "");
  assert.equal(escapeHTML("合法服务器 Linux/amd64"), "合法服务器 Linux/amd64");
});
