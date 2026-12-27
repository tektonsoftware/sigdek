// A stand-in for the Messages API, and a real `claude -p` session against it. It listens on
// 127.0.0.1, needs no API key and costs nothing: Claude Code runs as it would for anyone, hooks
// included, and gets its answers from here.
import { spawn } from "node:child_process";
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import http from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";

// runClaude runs `claude -p <prompt> <args>` in cwd, with a config folder of its own so that no
// person's settings, plugins or MCP servers change the result. It resolves to
//   tools     the tools Claude Code offered, by name, with their input schemas
//   messages  the conversation as Claude Code last sent it
//   code, out how claude exited, and what it printed
// calls are the tool calls to answer with, one a turn; then, and for every request that isn't
// the main conversation, the answer is "ok". trusted marks cwd as a folder the person trusts,
// which Claude Code asks for before it loads a plugin from a project's .claude/skills.
export async function runClaude({ cwd, prompt, args = [], env = {}, calls = [], trusted = false }) {
  const tools = new Map();
  const left = [...calls];
  let messages = [];
  const server = http.createServer((req, res) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      let j = {};
      try {
        j = JSON.parse(body);
      } catch {}
      for (const t of j.tools ?? []) if (t?.name) tools.set(t.name, t);
      if (!req.url.startsWith("/v1/messages") || req.url.includes("count_tokens")) {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(req.url.includes("count_tokens") ? '{"input_tokens":1}' : "{}");
        return;
      }
      const main = (j.tools ?? []).length > 0 && JSON.stringify(j.messages ?? "").includes(prompt);
      if (main) messages = j.messages;
      const call = main ? left.shift() : undefined;
      const content = call
        ? { type: "tool_use", id: `toolu_agent_check_${calls.length - left.length}`, name: call.name, input: call.input }
        : { type: "text", text: "ok" };
      const msg = {
        id: "msg_agent_check", type: "message", role: "assistant", model: j.model ?? "stand-in",
        content: [content], stop_reason: call ? "tool_use" : "end_turn", stop_sequence: null,
        usage: { input_tokens: 1, output_tokens: 1 },
      };
      if (!j.stream) {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify(msg));
        return;
      }
      res.writeHead(200, { "content-type": "text/event-stream", "cache-control": "no-cache" });
      const send = (type, data) => res.write(`event: ${type}\ndata: ${JSON.stringify({ type, ...data })}\n\n`);
      send("message_start", { message: { ...msg, content: [], stop_reason: null, usage: { input_tokens: 1, output_tokens: 0 } } });
      send("content_block_start", { index: 0, content_block: call ? { ...content, input: {} } : { type: "text", text: "" } });
      send("content_block_delta", { index: 0, delta: call ? { type: "input_json_delta", partial_json: JSON.stringify(call.input) } : { type: "text_delta", text: "ok" } });
      send("content_block_stop", { index: 0 });
      send("message_delta", { delta: { stop_reason: msg.stop_reason, stop_sequence: null }, usage: { output_tokens: 1 } });
      send("message_stop", {});
      res.end();
    });
  });
  await new Promise((ok) => server.listen(0, "127.0.0.1", ok));

  const config = mkdtempSync(join(tmpdir(), "sigdek-claude-"));
  if (trusted) {
    writeFileSync(join(config, ".claude.json"), JSON.stringify({ projects: { [realpathSync(cwd)]: { hasTrustDialogAccepted: true } } }));
  }
  const { code, out } = await new Promise((done) => {
    const p = spawn("claude", ["-p", prompt, "--setting-sources", "project,local", "--strict-mcp-config", "--output-format", "json", ...args], {
      cwd,
      env: {
        PATH: process.env.PATH, HOME: process.env.HOME, TMPDIR: process.env.TMPDIR ?? tmpdir(),
        ANTHROPIC_BASE_URL: `http://127.0.0.1:${server.address().port}`,
        ANTHROPIC_API_KEY: "agent-check-stand-in", // not a key: the stand-in accepts anything
        CLAUDE_CONFIG_DIR: config,
        CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1",
        ...env,
      },
      stdio: ["ignore", "pipe", "pipe"],
    });
    let out = "";
    p.stdout.on("data", (c) => (out += c));
    p.stderr.on("data", (c) => (out += c));
    const timer = setTimeout(() => p.kill(), 120_000);
    p.on("error", (e) => (out += String(e)));
    p.on("close", (code) => {
      clearTimeout(timer);
      done({ code, out });
    });
  });
  server.close();
  rmSync(config, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  return { tools, messages, code, out };
}
