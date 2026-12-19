// A fake agent: an MCP client over the node's MCP API, as Claude Code is one,
// with the web password as its bearer. It speaks JSON-RPC to /mcp, which
// answers each call alone (the API is stateless), and reads a tool's
// structured answer, or its refusal as an error carrying the tool's text.

export class Agent {
  private seq = 0;
  constructor(
    readonly origin: string,
    readonly password: string,
  ) {}

  // call runs one tool and is its structured answer; a refused call throws
  // AgentRefusal with the tool's words.
  async call(tool: string, args: Record<string, unknown> = {}, signal?: AbortSignal): Promise<any> {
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
    return r.structuredContent;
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
