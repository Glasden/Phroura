// phroura:managed: written by `phroura setup` and replaced on update. Edits are lost; delete this file to stop reporting.
// Tells the Phroura terminal what this pi session is doing (protocol appendix B).
import { AsyncLocalStorage } from "node:async_hooks";
import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { chmodSync, lstatSync, mkdirSync, unlinkSync } from "node:fs";
import { createConnection, createServer, type Socket } from "node:net";
import { homedir } from "node:os";
import { join } from "node:path";

const helper = join(homedir(), ".phroura", "bin", "phroura");
const events: string[] = /*EVENTS*/;

function report(event: string, e: any, ctx: any): void {
  try {
    if (ctx?.mode !== "tui") return;
    const sessions = ctx.sessionManager;
    const envelope: Record<string, unknown> = {
      event,
      mode: ctx.mode,
      sessionId: sessions?.getSessionId?.(),
      sessionFile: sessions?.getSessionFile?.(),
      cwd: ctx.cwd,
    };
    if (event.startsWith("session_") && typeof e?.reason === "string") envelope.reason = e.reason;
    if (event === "ui_prompt_end" && typeof ctx.isIdle === "function") envelope.idle = ctx.isIdle();
    // Detached and not awaited: pi may exit right after session_shutdown.
    const child = spawn(helper, ["hook", "pi", JSON.stringify(envelope)], { detached: true, stdio: "ignore" });
    child.on("error", () => {});
    child.unref();
  } catch {
    // Never disturb the agent.
  }
}

const bridgeVersion = 1;
const maxRequestBytes = 2 * 1024 * 1024;
const maxTextBytes = 256 * 1024;
const sendTimeoutMs = 3000;
const requestTimeoutMs = 1000;
const utf8 = new TextDecoder("utf-8", { fatal: true });

type PiContext = {
  mode: string;
  sessionManager: {
    getSessionId(): string;
    getSessionFile(): string | undefined;
    getLeafId(): string | null;
  };
  isIdle(): boolean;
  hasPendingMessages(): boolean;
  ui: { getEditorText(): string };
};

type Refusal = "running" | "waiting" | "draft" | "busy" | "conversation" | "unknown";
type Reply = (result: Record<string, unknown>) => void;

// Validate existing directories before creating anything underneath them. In
// particular, never follow a symlink under the home directory.
function socketAddress(uid: number): string {
  let dir = homedir();
  for (const name of [".phroura", "run", "pi"]) {
    dir = join(dir, name);
    try {
      mkdirSync(dir, { mode: 0o700 });
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== "EEXIST") throw err;
    }
    const info = lstatSync(dir);
    if (!info.isDirectory() || info.uid !== uid || (info.mode & 0o7777) !== 0o700) {
      throw new Error("unsafe Pi bridge directory");
    }
  }
  return join(dir, `${process.pid}.sock`);
}

function receive(socket: Socket, handle: (request: Record<string, unknown>, reply: Reply) => void): void {
  let received = 0;
  const chunks: Buffer[] = [];
  let timer = setTimeout(() => socket.destroy(), requestTimeoutMs);
  socket.on("error", () => socket.destroy());
  socket.once("close", () => clearTimeout(timer));
  socket.once("end", () => {
    if (!socket.isPaused()) socket.destroy();
  });
  const reply: Reply = result => {
    if (socket.writable) {
      socket.end(JSON.stringify({ version: bridgeVersion, ...result }) + "\n", () => socket.destroy());
    }
  };
  socket.on("data", (chunk: Buffer) => {
    const newline = chunk.indexOf(10);
    received += chunk.length;
    if (received > maxRequestBytes || (newline >= 0 && newline !== chunk.length - 1)) {
      socket.destroy();
      return;
    }
    if (newline < 0) {
      chunks.push(chunk);
      return;
    }
    clearTimeout(timer);
    timer = setTimeout(() => socket.destroy(), sendTimeoutMs + requestTimeoutMs);
    socket.pause();
    chunks.push(chunk.subarray(0, newline));
    try {
      const request: unknown = JSON.parse(utf8.decode(Buffer.concat(chunks, received - 1)));
      if (typeof request !== "object" || request === null || Array.isArray(request)) {
        return reply({ reason: "unknown" });
      }
      handle(request as Record<string, unknown>, reply);
    } catch {
      reply({ reason: "unknown" });
    } finally {
      chunks.length = 0;
    }
  });
}

function validText(text: unknown): text is string {
  return typeof text === "string" && text.trim().length > 0 &&
    Buffer.byteLength(text) <= maxTextBytes && !text.trimStart().startsWith("/") &&
    !/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/.test(text);
}

function userText(message: any): string | undefined {
  if (message?.role !== "user") return undefined;
  if (typeof message.content === "string") return message.content;
  if (Array.isArray(message.content) && message.content.length === 1 && message.content[0]?.type === "text") {
    return message.content[0].text;
  }
}

function chatBridge(pi: any, ctx: PiContext, pane: string) {
  const uid = process.getuid?.();
  if (uid === undefined || typeof ctx.sessionManager?.getLeafId !== "function" ||
      !ctx.sessionManager.getSessionFile() || typeof ctx.ui?.getEditorText !== "function") return;

  const address = socketAddress(uid);
  const generation = randomUUID();
  const origin = new AsyncLocalStorage<symbol>();
  let waiting = false;
  let closed = false;
  let pending: { key: symbol; text: string; finish: (sent: boolean) => void } | undefined;
  const sockets = new Set<Socket>();

  const server = createServer({ allowHalfOpen: true }, socket => {
    sockets.add(socket);
    socket.once("close", () => sockets.delete(socket));
    receive(socket, (request, reply) => {
      const refuse = (reason: Refusal) => reply({ reason });
      if (closed || request?.version !== bridgeVersion) return refuse("unknown");
      if (request.pane !== pane && !(request.op === "state" && request.pane === undefined)) {
        return refuse("conversation");
      }
      const manager = ctx.sessionManager;
      const sessionId = manager.getSessionId();
      const transcriptPath = manager.getSessionFile();
      if (!sessionId || !transcriptPath) return refuse("conversation");
      const leaf = manager.getLeafId() ?? "";
      const state = waiting ? "waiting" : ctx.isIdle() && !ctx.hasPendingMessages() ? "idle" : "running";
      const draft = state === "idle" && ctx.ui.getEditorText() !== "";
      if (request.op === "state") {
        return reply({
          state, pid: process.pid, pane, sessionId, transcriptPath, leaf, generation,
          ...(draft ? { draft: true } : {}),
        });
      }
      if (request.op !== "send" || !validText(request.text)) return refuse("unknown");
      if (request.sessionId !== sessionId || request.generation !== generation || request.leaf !== leaf) {
        return refuse("conversation");
      }
      if (state !== "idle") return refuse(state);
      if (pending) return refuse("busy");
      if (draft) return refuse("draft");

      const key = Symbol();
      const timer = setTimeout(() => finish(false), sendTimeoutMs);
      function finish(sent: boolean): void {
        if (pending?.key !== key) return;
        clearTimeout(timer);
        pending = undefined;
        if (sent) reply({ sent: true });
        else refuse("unknown");
      }
      const text = request.text;
      pending = { key, text, finish };
      try {
        // Pi's public send API returns void. Async provenance tells our message
        // apart from text coincidentally typed in the terminal at the same time.
        origin.run(key, () => pi.sendUserMessage(text, { expandPromptTemplates: false }));
      } catch {
        finish(false);
      }
    });
  });
  server.maxConnections = 16;
  function close(): void {
    if (closed) return;
    closed = true;
    pending?.finish(false);
    for (const socket of sockets) socket.destroy();
    server.close();
  }
  server.on("error", close);
  function listen(): void {
    if (closed) return;
    server.listen(address, () => {
      if (closed) return;
      try {
        chmodSync(address, 0o600);
      } catch {
        close();
      }
    });
  }

  // A killed Pi can leave a socket behind. A live listener (including a
  // duplicate copy of the extension) keeps its socket.
  const old = lstatSync(address, { throwIfNoEntry: false });
  if (old) {
    if (!old.isSocket() || old.uid !== uid) return;
    const probe = createConnection(address);
    const timer = setTimeout(() => probe.destroy(), requestTimeoutMs);
    probe.once("close", () => clearTimeout(timer));
    probe.once("connect", () => probe.destroy());
    probe.once("error", (err: NodeJS.ErrnoException) => {
      if (closed || err.code !== "ECONNREFUSED") return;
      try {
        const current = lstatSync(address, { throwIfNoEntry: false });
        if (current && (old.ino !== current.ino || old.dev !== current.dev)) return;
        if (current) unlinkSync(address);
        listen();
      } catch {
        close();
      }
    });
  } else {
    listen();
  }
  return {
    close,
    setWaiting(value: boolean) { waiting = value; },
    observe(message: unknown) {
      if (pending && origin.getStore() === pending.key && userText(message) === pending.text) {
        pending.finish(true);
      }
    },
  };
}

export default function phroura(pi: any): void {
  for (const event of events) {
    pi.on(event, (e: any, ctx: any) => {
      report(event, e, ctx);
    });
  }
  const pane = process.env.TMUX_PANE;
  if (!pane || !/^%[0-9]+$/.test(pane)) return;
  let bridge: ReturnType<typeof chatBridge>;
  pi.on("session_start", (_: unknown, ctx: PiContext) => {
    if (ctx.mode !== "tui") return;
    bridge?.close();
    bridge = undefined;
    try {
      bridge = chatBridge(pi, ctx, pane);
    } catch {
      // Bridge initialization never stops the TUI or the existing hooks.
    }
  });
  pi.on("session_shutdown", () => {
    bridge?.close();
    bridge = undefined;
  });
  pi.on("ui_prompt_start", () => bridge?.setWaiting(true));
  pi.on("ui_prompt_end", () => bridge?.setWaiting(false));
  pi.on("message_start", (event: { message: unknown }) => bridge?.observe(event.message));
}
