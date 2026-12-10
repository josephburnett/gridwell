import { test } from 'node:test';
import assert from 'node:assert/strict';
import { quitsWithNoWindow, sidecarName } from './platform';

test('each platform arm of main runs here', () => {
  assert.equal(quitsWithNoWindow('darwin'), false, 'the dock reopens a window on macOS');
  assert.equal(quitsWithNoWindow('linux'), true);
  assert.equal(quitsWithNoWindow('win32'), true);
  assert.equal(sidecarName('win32'), 'gridwell.exe');
  assert.equal(sidecarName('darwin'), 'gridwell');
  assert.equal(sidecarName('linux'), 'gridwell');
});
