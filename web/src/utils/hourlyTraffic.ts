/** Hourly byte totals from Master, not the instantaneous B/s rate. */
export interface HourlyTrafficBucket {
  hour: string; rx_bytes: string; tx_bytes: string; samples: number; resets?: number;
}
export interface HourlyTrafficReport {
  server_id: string; timezone?: string; buckets: HourlyTrafficBucket[];
}
export function makeHourlySeries(report: HourlyTrafficReport | null) {
  const rx: (number|null)[] = [], tx: (number|null)[] = [], labels: string[] = [];
  let totalRx = 0, totalTx = 0, validHours = 0;
  for (const bucket of report?.buckets ?? []) {
    const sampled = bucket.samples > 0;
    const rawRx = Number(bucket.rx_bytes), rawTx = Number(bucket.tx_bytes);
    const a = Number.isFinite(rawRx) && rawRx >= 0 ? rawRx : 0;
    const b = Number.isFinite(rawTx) && rawTx >= 0 ? rawTx : 0;
    labels.push(/^\d{4}-\d\d-\d\dT\d\d$/.test(bucket.hour) ? bucket.hour.slice(11) + ":00" : bucket.hour);
    rx.push(sampled ? a : null);
    tx.push(sampled ? b : null);
    if (sampled) { validHours++; totalRx += a; totalTx += b; }
  }
  return { rx, tx, labels, totals: { rx: totalRx, tx: totalTx, validHours } };
}
