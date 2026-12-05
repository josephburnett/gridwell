import { test } from 'node:test';
import assert from 'node:assert/strict';
import { IpcTotals, statsRecords } from './mainstats';

test('the hand-over says each process with its panes, the views, and each channel', () => {
  const ipc = new IpcTotals();
  ipc.add('gw:place', 4);
  ipc.add('gw:place', 10.25);
  ipc.add('gw:bounds', 1);
  const ram = (kb: number) => ({ memory: { workingSetSize: kb, peakWorkingSetSize: kb * 2 } });
  const recs = statsRecords(
    [
      { pid: 1, type: 'Browser', cpu: { percentCPUUsage: 2.5, cumulativeCPUUsage: 3 }, ...ram(100) },
      { pid: 2, type: 'Tab', cpu: { percentCPUUsage: 0 }, ...ram(200) },
      { pid: 3, type: 'Tab', cpu: { percentCPUUsage: 1 }, ...ram(300) },
    ],
    2,
    [{ paneId: 'p1', pid: 3, hidden: false }, { paneId: 'p2', pid: 3, hidden: true }],
    ipc,
  );
  assert.deepEqual(recs.map((r) => `${r.kind} ${r.msg}`), ['process Browser', 'process Tab', 'process Tab', 'views views at hand-over', 'ipc gw:bounds', 'ipc gw:place']);
  assert.deepEqual(recs[0].kv, { pid: '1', cpu_pct: '2.5', cpu_s: '3.0', mem_kb: '100', peak_kb: '200', panes: '' });
  assert.equal(recs[1].kv?.panes, 'root');
  assert.equal(recs[2].kv?.panes, 'p1 p2');
  assert.deepEqual(recs[3].kv, { live: '1', parked: '1' });
  assert.deepEqual(recs[5].kv, { count: '2', ms: '14.3', max_ms: '10.3' });
});
