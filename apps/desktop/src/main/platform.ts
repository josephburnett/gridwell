// The one read of the OS in main and the preloads (test/boundary pins it). A
// decision that differs by platform takes the platform as an input, so each
// arm runs under `node --test` on any OS.
export const PLATFORM: NodeJS.Platform = process.platform;

// On macOS the dock can reopen a window, so the process stays alive with none.
export function quitsWithNoWindow(p: NodeJS.Platform): boolean {
  return p !== 'darwin';
}

// Windows names a built binary gridwell.exe; see exeSuffixFor in
// internal/cli/serve.go.
export function sidecarName(p: NodeJS.Platform): string {
  return p === 'win32' ? 'gridwell.exe' : 'gridwell';
}
