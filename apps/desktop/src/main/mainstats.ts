// What main holds and has done, said at a dump's hand-over, a moment main is
// told of, never on a clock: one main/process record per Electron process,
// one main/ipc record per channel a handler answered, and one main/views.

import type { TraceEvent } from './trace';

// The part of Electron's ProcessMetric a record reads; sizes are in KB.
interface ProcessFacts {
  pid: number;
  type: string;
  cpu: { percentCPUUsage: number; cumulativeCPUUsage?: number };
  memory: { workingSetSize: number; peakWorkingSetSize: number };
}

// A live view as main holds it: its pane, its renderer's pid, and whether it
// is parked off the canvas.
export interface ViewFacts {
  paneId: string;
  pid: number;
  hidden: boolean;
}

interface Channel {
  count: number;
  ms: number;
  maxMs: number;
}

// IpcTotals is each channel's handled calls since boot, their ms and the
// longest, counted where register.ts registers every handler.
export class IpcTotals {
  private readonly channels = new Map<string, Channel>();

  add(channel: string, ms: number): void {
    const c = this.channels.get(channel) ?? { count: 0, ms: 0, maxMs: 0 };
    c.count++;
    c.ms += ms;
    c.maxMs = Math.max(c.maxMs, ms);
    this.channels.set(channel, c);
  }

  records(): TraceEvent[] {
    return [...this.channels].sort(([a], [b]) => a.localeCompare(b)).map(([channel, c]) => ({
      src: 'main', kind: 'ipc', msg: channel,
      kv: { count: String(c.count), ms: c.ms.toFixed(1), max_ms: c.maxMs.toFixed(1) },
    }));
  }
}

// statsRecords is the hand-over's records: each process with the panes its
// renderer draws (root for the page's own), then the views live and parked,
// then each IPC channel.
export function statsRecords(procs: ProcessFacts[], rootPid: number, views: ViewFacts[], ipc: IpcTotals): TraceEvent[] {
  const out: TraceEvent[] = procs.map((p) => {
    const panes = views.filter((v) => v.pid === p.pid).map((v) => v.paneId);
    if (p.pid === rootPid) panes.unshift('root');
    return {
      src: 'main', kind: 'process', msg: p.type,
      kv: {
        pid: String(p.pid), cpu_pct: p.cpu.percentCPUUsage.toFixed(1), cpu_s: (p.cpu.cumulativeCPUUsage ?? 0).toFixed(1),
        mem_kb: String(p.memory.workingSetSize), peak_kb: String(p.memory.peakWorkingSetSize), panes: panes.join(' '),
      },
    };
  });
  const parked = views.filter((v) => v.hidden).length;
  out.push({ src: 'main', kind: 'views', msg: 'views at hand-over', kv: { live: String(views.length - parked), parked: String(parked) } });
  return out.concat(ipc.records());
}
