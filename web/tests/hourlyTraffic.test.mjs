import test from "node:test";
import assert from "node:assert/strict";
import { makeHourlySeries } from "../src/utils/hourlyTraffic.ts";

test("hourly traffic uses actual bytes and leaves missing data as gaps", () => {
  const result = makeHourlySeries({ server_id: "one", timezone: "UTC", buckets: [
    { hour: "2026-11-02T03", rx_bytes: "123456", tx_bytes: "800", samples: 8 },
    { hour: "2026-11-02T04", rx_bytes: "0", tx_bytes: "0", samples: 0 },
    { hour: "2026-11-02T05", rx_bytes: "0", tx_bytes: "0", samples: 1 },
  ] });
  assert.deepEqual(result.labels, ["03:00", "04:00", "05:00"]);
  assert.deepEqual(result.rx, [123456, null, 0]);
  assert.deepEqual(result.tx, [800, null, 0]);
  assert.deepEqual(result.totals, { rx: 123456, tx: 800, validHours: 2 });
});

test("bad and absent hourly samples do not fabricate traffic", () => {
  assert.deepEqual(makeHourlySeries(null).totals, { rx: 0, tx: 0, validHours: 0 });
  const result = makeHourlySeries({ server_id: "one", buckets: [
    { hour: "bad", rx_bytes: "NaN", tx_bytes: "-12", samples: 1 }
  ] });
  assert.deepEqual(result.rx, [0]);
  assert.deepEqual(result.tx, [0]);
});
