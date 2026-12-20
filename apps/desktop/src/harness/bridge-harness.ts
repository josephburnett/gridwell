// Integration harness for the IPC contract. capture-harness calls the registry
// directly; this drives the whole path the wasm renderer uses, from
// window.gridwell.* through the preload bridge and the ipcMain handlers.
//
//   npm run build && xvfb-run -a electron dist/harness/bridge-harness.js
import { app, WebContentsView, Menu } from 'electron';
import * as http from 'node:http';
import type { AddressInfo } from 'node:net';
import * as path from 'node:path';
import { WebviewRegistry } from '../main/webviews';
import { AgentBox } from '../main/agentbox';
import { registerWebviewIpc } from '../main/register';
import { hostWindow } from './host';

function fail(msg: string): never {
  console.error('HARNESS FAIL:', msg);
  app.exit(1);
  throw new Error(msg);
}

// Main trusts window.gridwell only to the root's page at the client's origin,
// so the page is served over http, as the node serves the client.
async function serve(html: string): Promise<string> {
  const server = http.createServer((_req, res) => res.end(html));
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

// The same bridge on another origin: every verb refused.
const FOREIGN_HTML = `<title>foreign</title><script>
  window.gridwell.setMirrored({ paneIds: ['foreign'] })
    .then(() => console.log('FOREIGN_ACCEPTED'), (e) => console.log('FOREIGN_REFUSED ' + e));
</script>`;

const PAGE_HTML = `<title>host</title><script>
    (async () => {
      try {
        if (!window.gridwell) { console.log('BRIDGE_RESULT ' + JSON.stringify({err:'no window.gridwell'})); return; }
        // The caps declaration is a string contract between the preload and
        // the wasm's bridgeCaps. The key must exist as a boolean; a misspelled
        // caps object falls into the full-feature imputation and claims a
        // native url-view half a host may not implement.
        const caps = window.gridwell.caps;
        if (!caps || typeof caps.liveUrl !== 'boolean') {
          console.log('BRIDGE_RESULT ' + JSON.stringify({ err: 'caps contract broken: ' + JSON.stringify(caps) }));
          return;
        }
        await window.gridwell.placeWebview({
          paneId: 'p1', tileId: 'u1/7',
          url: 'data:text/html,' + encodeURIComponent('<title>Inner</title><body style="margin:0;background:#2980b9">y</body>'),
          bounds: { x: 0, y: 0, width: 400, height: 300 },
        });
        // The keyboard's owner crosses the real IPC seam to the registry.
        await window.gridwell.setKeyboard({ paneId: 'p1' });
        // The pump's pane set crosses the same seam, whole, and an empty set
        // is a set, not a missing one.
        await window.gridwell.setMirrored({ paneIds: ['p1', 'p2'] });
        await window.gridwell.setMirrored({ paneIds: [] });
        console.log('BRIDGE_PLACED');
        await new Promise(r => setTimeout(r, 1500));
        // A takeover hands the view to another pane, page and all, and a move
        // from a pane with no view is refused rather than dropped.
        await window.gridwell.moveWebview({
          fromPaneId: 'p1', toPaneId: 'w1:p1',
          bounds: { x: 20, y: 30, width: 300, height: 200 },
          hidden: false,
        });
        let refused = '';
        await window.gridwell.moveWebview({ fromPaneId: 'p9', toPaneId: 'p8', hidden: false })
          .catch((e) => { refused = String(e); });
        if (!refused.includes('no live view to move')) throw new Error('a move from an empty pane was not refused: ' + refused);
        console.log('BRIDGE_MOVED');
        await new Promise(r => setTimeout(r, 200));
        const f = await window.gridwell.removeWebview({ paneId: 'w1:p1' });
        console.log('BRIDGE_RESULT ' + JSON.stringify({ hasJpeg: f.jpegBase64.length > 0, title: f.title }));
      } catch (e) {
        console.log('BRIDGE_RESULT ' + JSON.stringify({ err: String(e) }));
      }
    })();
  </script>`;

app.whenReady().then(async () => {
  const win = await hostWindow().catch((e: unknown) => fail(String(e)));
  const root = new WebContentsView({
    webPreferences: {
      preload: path.join(__dirname, '..', 'preload', 'preload.js'),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: false,
    },
  });
  win.contentView.addChildView(root);
  root.setBounds({ x: 0, y: 0, width: 800, height: 600 });

  // Menu.popup is stubbed, because a native menu under xvfb would never be
  // dismissed.
  let popups = 0;
  const realPopup = Menu.prototype.popup;
  Menu.prototype.popup = function stubPopup(this: Menu): void {
    popups++;
  };
  const registry = new WebviewRegistry(win, root.webContents, {});
  const mirrored: string[][] = [];
  const origin = await serve(PAGE_HTML);
  registerWebviewIpc(registry, root.webContents, origin, win, (paneIds) => mirrored.push(paneIds), new AgentBox(win));

  let placedWC = -1;
  root.webContents.on('console-message', (_e, _level, message) => {
    if (message === 'BRIDGE_MOVED') {
      const wc = registry.webContentsFor('w1:p1');
      if (!wc || wc.id !== placedWC) fail(`the move did not carry the placed view (webContents ${wc?.id} vs ${placedWC})`);
      if (registry.has('p1')) fail('the old pane still holds the moved view');
      const b = registry.viewBoundsFor('w1:p1');
      if (JSON.stringify(b) !== JSON.stringify({ x: 20, y: 30, width: 300, height: 200 })) {
        fail(`MoveArgs.bounds did not reach the view: ${JSON.stringify(b)}`);
      }
      console.log('bridge ok: moveWebview carried the same view to w1:p1 with its bounds');
      return;
    }
    if (message === 'BRIDGE_PLACED') {
      placedWC = registry.webContentsFor('p1')?.id ?? -1;
      if (JSON.stringify(mirrored) !== JSON.stringify([['p1', 'p2'], []])) {
        fail(`setMirrored did not reach main as sent: ${JSON.stringify(mirrored)}`);
      }
      console.log('bridge ok: setMirrored carried both pane sets to main');

      if (registry.keyboardOwner() !== 'p1') fail(`KeyboardArgs did not reach the registry (owner=${registry.keyboardOwner()})`);
      console.log('bridge ok: setKeyboard named p1 the owner');

      registry.showMenu('p1');
      Menu.prototype.popup = realPopup;
      if (popups !== 1) fail(`the circle's menu popped ${popups} times`);
      console.log('bridge ok: the circle\'s menu popped once for pane p1');
      return;
    }
    if (!message.startsWith('BRIDGE_RESULT ')) return;
    const payload = JSON.parse(message.slice('BRIDGE_RESULT '.length));
    if (payload.err) fail(`renderer reported error: ${payload.err}`);
    if (!payload.hasJpeg) fail('freeze returned no JPEG over the IPC bridge');
    if (payload.title !== 'Inner') fail(`freeze title wrong over bridge: ${JSON.stringify(payload.title)}`);
    console.log(`bridge ok: freeze carried JPEG + title=${JSON.stringify(payload.title)} via preload→ipcMain→registry`);
    void serve(FOREIGN_HTML).then((foreign) => root.webContents.loadURL(foreign + '/'));
  });
  root.webContents.on('console-message', (_e, _level, message) => {
    if (message === 'FOREIGN_ACCEPTED') fail('a page off the client origin was answered by main');
    if (!message.startsWith('FOREIGN_REFUSED ')) return;
    if (!message.includes("the root window is not on the client's page")) fail(`the foreign page was refused for another reason: ${message}`);
    if (mirrored.length !== 2) fail(`a refused verb still reached main: ${JSON.stringify(mirrored)}`);
    console.log('bridge ok: the bridge on another origin is refused');
    console.log('HARNESS PASS');
    app.exit(0);
  });

  void root.webContents.loadURL(origin + '/');
  setTimeout(() => fail('no HARNESS PASS within 8s'), 8000);
});
