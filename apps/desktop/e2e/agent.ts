// A fake agent: an MCP client over the node's MCP API, as Claude Code is one,
// with the web password as its bearer. It speaks JSON-RPC to /mcp, which
// answers each call alone (the API is stateless), and reads a tool's
// structured answer, or its refusal as an error carrying the tool's text.

import type { Page } from '@playwright/test';

export class Agent {
  private seq = 0;
  constructor(
    readonly origin: string,
    readonly password: string,
  ) {}

  // call runs one tool and is its structured answer; a refused call throws
  // AgentRefusal with the tool's words.
  async call(tool: string, args: Record<string, unknown> = {}, signal?: AbortSignal): Promise<any> {
    return (await this.answer(tool, args, signal)).structuredContent;
  }

  // picture is look's picture of the screen, as its JPEG's base64, beside the
  // sight.
  async picture(session: string): Promise<{ sight: any; jpegBase64: string }> {
    const r = await this.answer('look', { session, picture: true });
    const image = (r.content ?? []).find((c: any) => c.type === 'image');
    if (!image || image.mimeType !== 'image/jpeg') throw new Error(`look answered no picture: ${JSON.stringify(r.content?.map((c: any) => c.type))}`);
    return { sight: r.structuredContent, jpegBase64: image.data };
  }

  private async answer(tool: string, args: Record<string, unknown>, signal?: AbortSignal): Promise<any> {
    const res = await fetch(this.origin + '/mcp', {
      method: 'POST',
      signal,
      headers: {
        Authorization: `Bearer ${this.password}`,
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
      },
      body: JSON.stringify({ jsonrpc: '2.0', id: ++this.seq, method: 'tools/call', params: { name: tool, arguments: args } }),
    });
    const body = await res.json();
    if (body.error) throw new Error(`${tool}: protocol error ${JSON.stringify(body.error)}`);
    const r = body.result;
    if (r.isError) throw new AgentRefusal(tool, (r.content ?? []).map((c: any) => c.text ?? '').join(''));
    return r;
  }

  // session is the one screen showing the node, the only one a spec opened.
  async session(): Promise<string> {
    const deadline = Date.now() + 10_000;
    for (;;) {
      const out = await this.call('sessions');
      if (out.sessions?.length === 1) return out.sessions[0].id;
      if (Date.now() > deadline) throw new Error(`want one screen, sessions = ${JSON.stringify(out)}`);
      await new Promise((r) => setTimeout(r, 100));
    }
  }
}

// picturePixel is a picture's size and the colour of its pixel x, y, as page
// decodes the JPEG.
export async function picturePixel(page: Page, jpegBase64: string, x: number, y: number): Promise<{ w: number; h: number; rgb: number[] }> {
  return page.evaluate(
    async ([b64, px, py]) => {
      const bytes = Uint8Array.from(atob(b64 as string), (ch) => ch.charCodeAt(0));
      const bmp = await createImageBitmap(new Blob([bytes], { type: 'image/jpeg' }));
      const c = new OffscreenCanvas(bmp.width, bmp.height);
      const g = c.getContext('2d')!;
      g.drawImage(bmp, 0, 0);
      const d = g.getImageData(Math.round(px as number), Math.round(py as number), 1, 1).data;
      return { w: bmp.width, h: bmp.height, rgb: [d[0], d[1], d[2]] };
    },
    [jpegBase64, x, y] as const,
  );
}

// AgentRefusal is a tool's refusal: its text, the reason the node or the
// page gave.
export class AgentRefusal extends Error {
  constructor(
    readonly tool: string,
    readonly text: string,
  ) {
    super(`${tool} refused: ${text}`);
  }
}

// Target is what press and wheel aim at, a form of client/sight.Target.
export type Target = Record<string, unknown>;

// Hand is an agent holding one screen: the user pressed Approve on its
// popup, and each call carries the lease.
export class Hand {
  constructor(
    readonly agent: Agent,
    readonly session: string,
    readonly lease: string,
  ) {}

  // act runs an acting tool on the screen, its answer the sight after.
  act(tool: string, args: Record<string, unknown>, signal?: AbortSignal): Promise<any> {
    return this.agent.call(tool, { session: this.session, lease: this.lease, ...args }, signal);
  }

  press(at: Target, opts: { button?: string; modifiers?: string[]; to?: Target } = {}, signal?: AbortSignal): Promise<any> {
    return this.act('press', { at, ...opts }, signal);
  }

  wheel(at: Target, dy: number, modifiers: string[] = []): Promise<any> {
    return this.act('wheel', { at, dy, modifiers });
  }

  type(text: string): Promise<any> {
    return this.act('type', { text });
  }

  key(...keys: string[]): Promise<any> {
    return this.act('key', { keys });
  }

  look(): Promise<any> {
    return this.agent.call('look', { session: this.session });
  }

  release(): Promise<any> {
    return this.agent.call('release', { session: this.session, lease: this.lease });
  }
}

// holding asks for the one screen showing the node and approves the ask with
// the user's own mouse, as only the user can.
export async function holding(window: Page, agent: Agent, name = 'Claude'): Promise<Hand> {
  const session = await agent.session();
  const take = agent.call('take', { session, name });
  const approve = window.locator('#gw-control-approve');
  await approve.waitFor({ timeout: 10_000 });
  const b = (await approve.boundingBox())!;
  await window.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
  const { lease } = await take;
  await window.locator('#gw-control-box').waitFor({ timeout: 10_000 });
  return new Hand(agent, session, lease);
}
