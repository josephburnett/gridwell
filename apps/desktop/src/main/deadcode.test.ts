import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, statSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join, relative, resolve } from 'node:path';
import { API, SymbolFlags, type Symbol } from 'typescript/unstable/sync';
import type { Node } from 'typescript/unstable/ast';
import { isIdentifier } from 'typescript/unstable/ast/is';

// Unused-export check for the Electron main process and its preloads.
//
// tsc's noUnusedLocals catches a dead local but says nothing about a dead
// export: a function, constant, or type that nothing imports compiles clean
// forever. This walks the real program through the TypeScript compiler's own
// API, so it adds no dependency. For every export of src/main/*.ts and
// src/preload/*.ts it counts references from other non-test files under src/:
// main, preload, and the harnesses (src/harness ships as the check-electron
// gate, so an export only it uses is live). Zero references fails, naming the
// symbol. *.test.ts files do not count; an export whose only reader is its own
// unit test goes in ALLOWED below with a reason, so the exception is written
// down rather than silent.

const here = dirname(fileURLToPath(import.meta.url)); // apps/desktop/src/main
const desktop = resolve(here, '../..');
const srcDir = join(desktop, 'src');

// ALLOWED: "<file relative to src>:<export>" → why the export is kept with no
// non-test reader. Keep it short; every entry is a standing exception.
const ALLOWED: Record<string, string> = {
  'main/picture.ts:compose':
    'the pure layering drawPicture reads; its clipping and channel order are unit-tested directly',
  'main/picture.ts:pxRect':
    'the CSS-to-capture-pixel rounding drawPicture reads; unit-tested directly',
  'main/picture.ts:rgbOf':
    'the colour reading drawPicture reads for a fill; unit-tested directly',
  'main/viewutil.ts:parseHistory':
    'the pure validator behind reviveNavigation; its clamping and rejection cases are unit-tested directly',
  'main/viewutil.ts:classifyRightPress':
    'the reference implementation of the right-press classification the sandboxed preload must inline; unit-tested as the owner',
  'main/viewutil.ts:RIGHT_DRAG_THRESHOLD':
    'the declared right-drag distance; classifyRightPress defaults to it, so only the test that classifies around it names it',
  'main/viewutil.ts:RIGHT_DRAG_TIME_MS':
    'the declared right-drag hold; classifyRightPress defaults to it, so only the test that classifies around it names it',
  'main/focusguard.ts:GuardInput':
    'the decision\'s input shape; the executor builds it inline as an object literal, so only the table test names the type',
  'main/focusguard.ts:GuardAction':
    'the decision\'s output shape; the executor switches on act.kind, so only the table test names the type',
  'main/capture.ts:CAPTURE_TIMEOUT_MS':
    'the declared capture bound; captureAttempt and captureJpegBase64 default to it, so only the test that waits it out names it',
  'main/viewtrace.ts:WINDOW_SETTLE_MS':
    'the declared settle for a window drag\'s records; windowStateRecorder waits it, so only the test that ticks past it names it',
  'main/forwardeddrag.ts:CURSOR_POLL_MS':
    'the declared cursor poll; ForwardedDrag waits it, so only the test that reads what it scheduled names it',
  'main/forwardeddrag.ts:forwardedDragStep':
    'the step table ForwardedDrag reads; its rows are unit-tested directly',
  'main/forwardeddrag.ts:polledStep':
    'the step ForwardedDrag reads off each cursor read; its rows are unit-tested directly',
  'main/capture.ts:MIRROR_INTERVAL_MS':
    'the declared mirror cadence; MirrorPump waits it, so only the test that reads what it scheduled names it',
  'main/capture.ts:CaptureAttempt':
    'the labelled outcome of one capture; captureAttempt returns it and describeAttempt takes it, and the executor holds it in an inferred const',
  'main/quit.ts:QUIT_FLUSH_WATCHDOG_MS':
    'the declared quit-flush bound; QuitFlush caps its own wait with it, so only the tests that wait it out name it',
  'main/capturestreak.ts:AttemptKind':
    'the decision\'s input vocabulary; the executor passes attempt.kind structurally, so only the table test names the type',
  'main/capturestreak.ts:StreakReport':
    'the decision\'s report shape; the executor switches on report.kind, so only the table test names the type',
  'main/trace.ts:TraceClient':
    'the main process has one ring, module-level like internal/trace.Default; trace(), logLine() and startTrace() are the app\'s ways onto it, so only its own test constructs one',
  'main/trace.ts:lineEvent':
    'the decision of which console lines logLine traces; logLine applies it, so only its test names it',
  'main/crashlog.ts:redact':
    'the one redaction of the node\'s secrets; LineTail applies it on the way in, so only the test that feeds it serve.go\'s lines names it',
  'main/crashlog.ts:LineTail':
    'the bounded tail\'s type; crashlog holds its two instances, so only the test that overruns one constructs another',
  'main/crashlog.ts:dumpsDir':
    'config.Dir and config.DumpsDir\'s copy; writeCrashFile applies it, so only the test that pins it against config.go names it',
  'main/crashlog.ts:crashFileName':
    'internal/trace.DumpName\'s shape for a crash; writeCrashFile applies it, so only its test names it',
  'main/crashlog.ts:crashText':
    'the crash file\'s text; writeCrashFile writes it, so only the test that reads it names it',
  'main/trace.ts:RENDERER_LOG_CAP':
    'the declared cap on traced renderer lines; lineEvent applies it, so only the test that crosses it names it',
  'main/trace.ts:TRACE_MAX_MSG':
    'the declared message cap, api/tracewire.MaxMsg\'s copy; truncate applies it, so only the test that overruns it names it',
  'main/trace.ts:TRACE_FLUSH_BATCH':
    'the declared batch, client/trace.FlushBatch\'s copy; needFlush applies it, so only the test that fills it names it',
  'main/trace.ts:TRACE_FLUSH_MS':
    'the declared flush window, cadence.TraceFlushMs\'s copy; needFlush and startTrace apply it, so only the test that advances past it names it',
  'main/capturestreak.ts:StreakDecision':
    'the decision\'s output shape; the executor reads its fields, so only the table test names the type',
};

function walkTs(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walkTs(p, out);
    else if (name.endsWith('.ts') && !name.endsWith('.test.ts') && !name.endsWith('.d.ts')) out.push(p);
  }
  return out;
}

function isChecked(file: string): boolean {
  const rel = relative(srcDir, file);
  return rel.startsWith('main/') || rel.startsWith('preload/');
}

test('every export of src/main and src/preload has a reader outside its own file', () => {
  const files = walkTs(srcDir);
  const config = join(desktop, 'tsconfig.json');
  const api = new API({ cwd: desktop });
  try {
    const project = api.updateSnapshot({ openProjects: [config] }).getProject(config);
    assert.ok(project, 'tsconfig.json must load as a project');
    const { program, checker } = project;
    const resolveAlias = (sym: Symbol): Symbol =>
      sym.flags & SymbolFlags.Alias ? checker.getAliasedSymbol(sym) : sym;

    // One pass over every non-test file: which files reference which symbol.
    const readers = new Map<Symbol, Set<string>>();
    for (const file of files) {
      const sf = program.getSourceFile(file);
      assert.ok(sf, `program is missing ${file}`);
      const ids: Node[] = [];
      const visit = (node: Node): undefined => {
        if (isIdentifier(node)) ids.push(node);
        node.forEachChild(visit);
        return undefined;
      };
      visit(sf);
      for (const sym of checker.getSymbolAtLocation(ids)) {
        if (!sym) continue;
        const target = resolveAlias(sym);
        let set = readers.get(target);
        if (!set) readers.set(target, (set = new Set()));
        set.add(file);
      }
    }

    const dead: string[] = [];
    const staleAllow = new Set(Object.keys(ALLOWED));
    for (const file of files.filter(isChecked)) {
      const sf = program.getSourceFile(file)!;
      const moduleSym = checker.getSymbolAtLocation(sf);
      if (!moduleSym) continue; // a script with no exports
      for (const exp of checker.getExportsOfModule(moduleSym)) {
        const key = `${relative(srcDir, file)}:${exp.name}`;
        const from = readers.get(resolveAlias(exp)) ?? new Set<string>();
        const used = [...from].some((f) => f !== file);
        if (key in ALLOWED) {
          staleAllow.delete(key);
          if (used) dead.push(`${key} is in ALLOWED but has a reader now — drop the entry`);
          continue;
        }
        if (!used) dead.push(`${key} has no reader outside its file — delete it, drop the export, or add it to ALLOWED with a reason`);
      }
    }
    for (const key of staleAllow) dead.push(`ALLOWED names ${key}, which is not an export any more — drop the entry`);
    assert.equal(dead.length, 0, 'dead exports:\n  ' + dead.join('\n  '));
  } finally {
    api.close();
  }
});
