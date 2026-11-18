// phroura:managed: written by `phroura setup` and replaced on update. Edits are lost; delete this file to stop reporting.
// Tells the Phroura terminal what this pi session is doing (protocol appendix B).
import { AsyncLocalStorage } from "node:async_hooks";
import { spawn } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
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
  model?: PiModel;
  scopedModels: readonly { model: PiModel }[];
  modelRegistry: { getAvailable(): PiModel[] };
};

type PiModel = { provider: string; id: string; name?: string };
type ModelLevels = (model: PiModel) => string[];
type Refusal = "running" | "waiting" | "draft" | "busy" | "conversation" | "changed" | "unknown";
type Reply = (result: Record<string, unknown>) => void;

// Some older Pi releases can send messages but lack the model API. Resolve
// the optional module only when the picker is used so the bridge still loads.
let levelAPI: Promise<ModelLevels | undefined> | undefined;
function modelLevels(): Promise<ModelLevels | undefined> {
  return levelAPI ??= import("@earendil-works/pi-ai/models")
    .then(api => api.getSupportedThinkingLevels as ModelLevels).catch(() => undefined);
}

function modelKey(model: PiModel | undefined): string | undefined {
  if (!model?.provider || !model.id || model.provider.includes("/")) return;
  const id = model.provider + "/" + model.id;
  if (Buffer.byteLength(id) <= 256 && !/[\s\p{Cc}\p{Cf}\p{Cs}]/u.test(id)) return id;
}

function modelName(model: PiModel): string | undefined {
  const name = model.name;
  if (name && Buffer.byteLength(name) <= 64 && !/[\p{Cc}\p{Cf}\p{Cs}]/u.test(name)) return name;
}

function modelOptions(ctx: PiContext, levels: ModelLevels) {
  const options = new Map<string, { model: PiModel; option: { id: string; name?: string; efforts: string[] } }>();
  let bytes = 0;
  const add = (model: PiModel | undefined) => {
    const id = modelKey(model);
    if (!model || !id || options.has(id)) return;
    const efforts = levels(model);
    const option = { id, name: modelName(model), efforts };
    bytes += Buffer.byteLength(JSON.stringify(option)) + 1;
    if (bytes <= 192 * 1024) options.set(id, { model, option });
  };
  // Keep the active choice visible even outside a scope or a truncated list.
  add(ctx.model);
  const scoped = ctx.scopedModels;
  const available = scoped.length > 0 ? scoped : ctx.modelRegistry.getAvailable();
  for (const item of available) {
    if (options.size >= 512 || bytes >= 192 * 1024) break;
    add("model" in item ? item.model : item);
  }
  return options;
}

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
  let changingModel = false;
  let pending: { key: symbol; text: string; finish: (sent: boolean) => void } | undefined;
  const sockets = new Set<Socket>();

  function activity(): "running" | "waiting" | "idle" {
    return waiting ? "waiting" : ctx.isIdle() && !ctx.hasPendingMessages() ? "idle" : "running";
  }

  function modelGuard(): Refusal | undefined {
    const state = activity();
    if (state !== "idle") return state;
    if (pending) return "busy";
    if (ctx.ui.getEditorText() !== "") return "draft";
  }

  async function picker(request: Record<string, unknown>, reply: Reply, socket: Socket) {
    const deadline = Date.now() + sendTimeoutMs;
    const expired = () => socket.destroyed || Date.now() >= deadline;
    const levels = await modelLevels();
    if (closed || expired() || !levels || typeof pi.setModel !== "function" || typeof pi.setThinkingLevel !== "function" ||
        typeof pi.getThinkingLevel !== "function" || !Array.isArray(ctx.scopedModels)) return reply({ reason: "unknown" });
    const manager = ctx.sessionManager;
    const sessionId = manager.getSessionId();
    if (manager.getSessionFile() !== request.transcriptPath || !sessionId) return reply({ reason: "conversation" });
    const current = () => {
      const id = modelKey(ctx.model);
      return id && ctx.model ? { id, name: modelName(ctx.model), effort: pi.getThinkingLevel() } : undefined;
    };
    const selection = current();
    const binding = createHash("sha256").update(JSON.stringify([
      process.pid, pane, sessionId, request.transcriptPath, generation, manager.getLeafId(), selection?.id, selection?.effort,
    ])).digest("hex");
    if (request.op === "models") {
      const models = request.currentOnly === true ? [] : Array.from(modelOptions(ctx, levels).values(), x => x.option);
      return reply({ current: selection, models, binding });
    }
    if (changingModel) return reply({ reason: "busy" });
    const reason = modelGuard();
    if (reason) return reply({ reason });
    if (request.binding !== binding) return reply({ reason: "changed" });
    const choice = typeof request.model === "string" && modelOptions(ctx, levels).get(request.model);
    if (!choice || request.effort !== undefined && !choice.option.efforts.includes(request.effort as string)) {
      return reply({ reason: "changed" });
    }
    if (expired()) return reply({ reason: "unknown" });
    changingModel = true;
    try {
      if (selection?.id !== choice.option.id) {
        if (!await pi.setModel(choice.model)) return reply({ reason: "unknown" });
        // Auth and other extensions can run while setModel awaits. Its own
        // model_change advances the leaf. Re-read this session before setting effort.
        if (closed || expired() || manager.getSessionId() !== sessionId || modelKey(ctx.model) !== choice.option.id || modelGuard()) {
          return reply({ reason: "unknown" });
        }
      }
      if (request.effort !== undefined) pi.setThinkingLevel(request.effort);
      const actual = current();
      if (!actual || actual.id !== choice.option.id || request.effort !== undefined && actual.effort !== request.effort) {
        return reply({ reason: "unknown" });
      }
      reply({ sent: true, current: actual });
    } finally {
      changingModel = false;
    }
  }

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
      const state = activity();
      const draft = state === "idle" && ctx.ui.getEditorText() !== "";
      if (request.op === "state") {
        return reply({
          state, pid: process.pid, pane, sessionId, transcriptPath, leaf, generation,
          ...(draft ? { draft: true } : {}),
        });
      }
      if (request.op === "models" || request.op === "model") {
        void picker(request, reply, socket).catch(() => refuse("unknown"));
        return;
      }
      if (request.op !== "send" || !validText(request.text)) return refuse("unknown");
      if (request.sessionId !== sessionId || request.generation !== generation || request.leaf !== leaf) {
        return refuse("conversation");
      }
      if (state !== "idle") return refuse(state);
      if (pending || changingModel) return refuse("busy");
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
