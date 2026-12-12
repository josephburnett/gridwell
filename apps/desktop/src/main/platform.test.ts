import { test } from 'node:test';
import assert from 'node:assert/strict';
import { asksWindowServer, quitsWithNoWindow, sidecarName } from './platform';

test('each platform arm of main runs here', () => {
  assert.equal(quitsWithNoWindow('darwin'), false, 'the dock reopens a window on macOS');
  assert.equal(quitsWithNoWindow('linux'), true);
  assert.equal(quitsWithNoWindow('win32'), true);
  assert.equal(sidecarName('win32'), 'gridwell.exe');
  assert.equal(sidecarName('darwin'), 'gridwell');
  assert.equal(sidecarName('linux'), 'gridwell');
});

test('asksWindowServer: macOS alone, whose parked view tells main nothing', () => {
  assert.equal(asksWindowServer('darwin'), true);
  assert.equal(asksWindowServer('linux'), false);
  assert.equal(asksWindowServer('win32'), false);
});
