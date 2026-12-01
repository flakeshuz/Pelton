"use strict";

const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");

const SESSION_COOKIE = "pelton_web";
const MAX_CALL_BODY = 64 * 1024 * 1024;
const EVENT_BUFFER = 128;
const EVENT_HEARTBEAT_MS = 20_000;
const WEB_MARKER = '<meta name="pelton-runtime" content="web">';
const WASM_READY_TIMEOUT_MS = 30_000;

const MIME_TYPES = new Map([
  [".css", "text/css; charset=utf-8"],
  [".html", "text/html; charset=utf-8"],
  [".ico", "image/x-icon"],
  [".js", "text/javascript; charset=utf-8"],
  [".json", "application/json; charset=utf-8"],
  [".png", "image/png"],
  [".svg", "image/svg+xml"],
  [".wasm", "application/wasm"],
  [".webp", "image/webp"],
  [".woff", "font/woff"],
  [".woff2", "font/woff2"],
]);

function createWebHost({ assetsDir, invoke, port = 8086, host = "127.0.0.1", log = console }) {
  if (typeof assetsDir !== "string" || assetsDir.length === 0) {
    throw new TypeError("assetsDir is required");
  }
  if (typeof invoke !== "function") {
    throw new TypeError("invoke callback is required");
  }
  if (host !== "127.0.0.1") {
    throw new TypeError("Pelton web host must bind to IPv4 loopback");
  }
  if (!Number.isInteger(port) || port < 0 || port > 65535) {
    throw new RangeError("port must be an integer from 0 to 65535");
  }

  const root = fs.realpathSync(path.resolve(assetsDir));
  const token = crypto.randomBytes(32).toString("base64url");
  const subscribers = new Set();
  let authority;

  const server = http.createServer((request, response) => {
    setSecurityHeaders(response);
    if (request.headers.host !== authority) {
      log.warn?.("reject browser request with unexpected host", {
        host: request.headers.host,
        remote: request.socket.remoteAddress,
      });
      return sendText(response, 421, "unexpected host");
    }

    switch (request.url?.split("?", 1)[0]) {
      case "/__pelton/ping":
        return servePing(request, response);
      case "/__pelton/call":
        return serveCall(request, response);
      case "/__pelton/events":
        return serveEvents(request, response);
      default:
        return serveAsset(request, response);
    }
  });

  function expectedOrigin() {
    return `http://${authority}`;
  }

  function authorized(request) {
    const cookieHeader = request.headers.cookie ?? "";
    for (const part of cookieHeader.split(";")) {
      const separator = part.indexOf("=");
      if (separator < 0 || part.slice(0, separator).trim() !== SESSION_COOKIE) {
        continue;
      }
      const candidate = Buffer.from(part.slice(separator + 1).trim());
      const expected = Buffer.from(token);
      return candidate.length === expected.length && crypto.timingSafeEqual(candidate, expected);
    }
    return false;
  }

  function sameOrigin(request, { required }) {
    const origin = request.headers.origin;
    if (!origin) {
      return !required;
    }
    return origin === expectedOrigin();
  }

  function servePing(request, response) {
    if (request.method !== "GET") {
      return sendText(response, 405, "method not allowed");
    }
    if (!sameOrigin(request, { required: false })) {
      return sendText(response, 403, "origin refused");
    }
    if (request.headers["x-pelton-request"] !== "1") {
      return sendText(response, 403, "request marker missing");
    }
    if (!authorized(request)) {
      return sendText(response, 401, "session refused");
    }
    response.writeHead(204);
    response.end();
  }

  async function serveCall(request, response) {
    if (request.method !== "POST") {
      return sendText(response, 405, "method not allowed");
    }
    if (!sameOrigin(request, { required: true })) {
      return sendText(response, 403, "origin refused");
    }
    if (request.headers["x-pelton-request"] !== "1") {
      return sendText(response, 403, "request marker missing");
    }
    if (!authorized(request)) {
      return sendText(response, 401, "session refused");
    }
    if (mediaType(request.headers["content-type"]) !== "application/json") {
      return sendText(response, 415, "content type must be application/json");
    }

    let call;
    try {
      call = await readCall(request);
    } catch (error) {
      return sendBridgeError(response, 400, "TypeError", "invalid call", error.message);
    }
    if (call.methodID === undefined && !call.methodName) {
      return sendBridgeError(response, 400, "TypeError", "binding method is missing", "");
    }
    if (call.methodID !== undefined && call.methodName !== undefined) {
      return sendBridgeError(response, 400, "TypeError", "binding method is ambiguous", "");
    }
    if (call.methodID !== undefined && (!Number.isInteger(call.methodID) || call.methodID < 0 || call.methodID > 0xffffffff)) {
      return sendBridgeError(response, 400, "TypeError", "invalid binding method id", "");
    }
    if (call.methodName !== undefined && (typeof call.methodName !== "string" || call.methodName.length === 0)) {
      return sendBridgeError(response, 400, "TypeError", "invalid binding method name", "");
    }
    if (!Array.isArray(call.args)) {
      return sendBridgeError(response, 400, "TypeError", "binding arguments must be an array", "");
    }

    try {
      const controller = new AbortController();
      const abortCall = () => controller.abort();
      request.once("aborted", abortCall);
      response.once("close", () => {
        if (!response.writableEnded) {
          abortCall();
        }
      });
      const result = await invoke(call, { signal: controller.signal });
      if (response.destroyed || response.writableEnded) {
        return;
      }
      response.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
      response.end(JSON.stringify(result) + "\n");
    } catch (error) {
      if (response.destroyed || response.writableEnded) {
        return;
      }
      const kind = typeof error?.kind === "string" ? error.kind : "RuntimeError";
      const status = kind === "RuntimeError" ? 500 : 400;
      sendBridgeError(response, status, kind, error?.message ?? "binding call failed", error?.cause ?? "");
    }
  }

  function serveEvents(request, response) {
    if (request.method !== "GET") {
      return sendText(response, 405, "method not allowed");
    }
    if (!sameOrigin(request, { required: false })) {
      return sendText(response, 403, "origin refused");
    }
    if (!authorized(request)) {
      return sendText(response, 401, "session refused");
    }
    response.writeHead(200, {
      "Cache-Control": "no-cache",
      "Connection": "keep-alive",
      "Content-Type": "text/event-stream; charset=utf-8",
      "X-Accel-Buffering": "no",
    });
    response.flushHeaders();
    response.write(": connected\n\n");

    const subscriber = { response, queue: [], blocked: false, closed: false };
    subscribers.add(subscriber);
    const heartbeat = setInterval(() => {
      writeEvent(subscriber, ": keepalive\n\n");
    }, EVENT_HEARTBEAT_MS);
    heartbeat.unref();
    response.on("close", () => {
      clearInterval(heartbeat);
      subscribers.delete(subscriber);
      subscriber.closed = true;
    });
  }

  async function serveAsset(request, response) {
    if (request.method !== "GET" && request.method !== "HEAD") {
      return sendText(response, 405, "method not allowed");
    }
    let pathname;
    try {
      pathname = decodeURIComponent(new URL(request.url, expectedOrigin()).pathname);
    } catch {
      return sendText(response, 400, "invalid asset path");
    }
    const relative = path.posix.normalize(pathname).replace(/^\/+/, "");
    if (relative === "" || relative === "." || relative === "index.html") {
      return serveIndex(request, response);
    }

    const fullPath = path.resolve(root, relative);
    if (!insideRoot(root, fullPath)) {
      return sendText(response, 404, "not found");
    }
    try {
      const realPath = await fs.promises.realpath(fullPath);
      if (!insideRoot(root, realPath)) {
        return sendText(response, 404, "not found");
      }
      const stats = await fs.promises.stat(realPath);
      if (!stats.isFile()) {
        return sendText(response, 404, "not found");
      }
      const data = await fs.promises.readFile(realPath);
      response.writeHead(200, {
        "Content-Length": data.length,
        "Content-Type": MIME_TYPES.get(path.extname(fullPath).toLowerCase()) ?? "application/octet-stream",
      });
      if (request.method === "HEAD") {
        response.end();
      } else {
        response.end(data);
      }
    } catch (error) {
      if (error?.code !== "ENOENT" && error?.code !== "ENOTDIR") {
        log.error?.("read browser asset", { path: fullPath, error });
        return sendText(response, 500, "browser asset unavailable");
      }
      if (relative.startsWith("assets/") || path.posix.basename(relative).includes(".")) {
        return sendText(response, 404, "not found");
      }
      return serveIndex(request, response);
    }
  }

  async function serveIndex(request, response) {
    let index;
    try {
      const indexPath = await fs.promises.realpath(path.join(root, "index.html"));
      if (!insideRoot(root, indexPath)) {
        return sendText(response, 500, "browser entrypoint unavailable");
      }
      index = await fs.promises.readFile(indexPath, "utf8");
    } catch (error) {
      log.error?.("read browser entrypoint", { error });
      return sendText(response, 500, "browser entrypoint unavailable");
    }
    if (!index.includes("</head>")) {
      return sendText(response, 500, "browser entrypoint has no head element");
    }
    const body = index.replace("</head>", `${WEB_MARKER}</head>`);
    response.setHeader("Set-Cookie", `${SESSION_COOKIE}=${token}; Path=/; HttpOnly; SameSite=Strict`);
    response.writeHead(200, {
      "Content-Length": Buffer.byteLength(body),
      "Content-Type": "text/html; charset=utf-8",
    });
    response.end(request.method === "HEAD" ? undefined : body);
  }

  function publish(name, data) {
    if (typeof name !== "string" || name.length === 0) {
      throw new TypeError("event name is required");
    }
    const encoded = `data: ${JSON.stringify({ name, data })}\n\n`;
    for (const subscriber of subscribers) {
      writeEvent(subscriber, encoded);
    }
  }

  function writeEvent(subscriber, data) {
    if (subscriber.closed) {
      return;
    }
    if (subscriber.blocked) {
      subscriber.queue.push(data);
      if (subscriber.queue.length > EVENT_BUFFER) {
        subscriber.closed = true;
        subscribers.delete(subscriber);
        subscriber.response.destroy(new Error("browser event client fell behind"));
      }
      return;
    }
    if (!subscriber.response.write(data)) {
      subscriber.blocked = true;
      subscriber.response.once("drain", () => {
        subscriber.blocked = false;
        while (!subscriber.blocked && subscriber.queue.length > 0 && !subscriber.closed) {
          subscriber.blocked = !subscriber.response.write(subscriber.queue.shift());
        }
      });
    }
  }

  async function listen() {
    await new Promise((resolve, reject) => {
      server.once("error", reject);
      server.listen(port, host, resolve);
    });
    const address = server.address();
    authority = `${host}:${address.port}`;
    return { host, port: address.port, url: expectedOrigin() + "/" };
  }

  async function close() {
    for (const subscriber of subscribers) {
      subscriber.closed = true;
      subscriber.response.end();
    }
    subscribers.clear();
    if (!server.listening) {
      return;
    }
    await new Promise((resolve, reject) => {
      server.close((error) => error ? reject(error) : resolve());
    });
  }

  return { close, listen, publish, server };
}

async function startWasmWebHost({
  assetsDir,
  wasmExecPath,
  wasmPath,
  sqliteHostPath,
  port = Number(process.env.PELTON_WEB_PORT || 8086),
  log = console,
}) {
  if (typeof wasmPath !== "string" || typeof wasmExecPath !== "string" || typeof sqliteHostPath !== "string") {
    throw new TypeError("wasmPath, wasmExecPath, and sqliteHostPath are required");
  }
  require(sqliteHostPath);
  globalThis.require = require;
  globalThis.fs = fs;
  globalThis.path = path;
  globalThis.TextEncoder ??= require("node:util").TextEncoder;
  globalThis.TextDecoder ??= require("node:util").TextDecoder;
  globalThis.performance ??= require("node:perf_hooks").performance;
  globalThis.crypto ??= require("node:crypto").webcrypto;
  require(wasmExecPath);

  let resolveReady;
  let rejectReady;
  const ready = new Promise((resolve, reject) => {
    resolveReady = resolve;
    rejectReady = reject;
  });
  let host;
  const queuedEvents = [];
  const previous = {
    peltonEmit: globalThis.peltonEmit,
    peltonHostReady: globalThis.peltonHostReady,
    peltonInvoke: globalThis.peltonInvoke,
    peltonCancel: globalThis.peltonCancel,
    peltonShutdown: globalThis.peltonShutdown,
    peltonHostQuit: globalThis.peltonHostQuit,
  };
  globalThis.peltonHostReady = resolveReady;
  globalThis.peltonEmit = (name, dataJSON) => {
    let data;
    try {
      data = JSON.parse(dataJSON);
    } catch (error) {
      log.error?.("decode WASM event", { name, error });
      return;
    }
    if (host) {
      host.publish(name, data);
    } else {
      queuedEvents.push([name, data]);
    }
  };

  const go = new globalThis.Go();
  go.argv = ["pelton", "web"];
  go.env = { ...process.env };
  const runPromise = fs.promises.readFile(wasmPath)
    .then((bytes) => WebAssembly.instantiate(bytes, go.importObject))
    .then(({ instance }) => go.run(instance));
  runPromise.then(
    () => rejectReady(new Error("Go/WASM application exited before signaling startup readiness")),
    rejectReady,
  );
  const timeout = setTimeout(() => rejectReady(new Error("Go/WASM application did not signal startup readiness")), WASM_READY_TIMEOUT_MS);
  try {
    await ready;
  } catch (error) {
    globalThis.peltonEmit = previous.peltonEmit;
    globalThis.peltonHostReady = previous.peltonHostReady;
    throw error;
  } finally {
    clearTimeout(timeout);
  }

  try {
    host = createWebHost({
      assetsDir,
      invoke: async (call, { signal }) => {
        if (typeof globalThis.peltonInvoke !== "function") {
          throw Object.assign(new Error("Go/WASM binding bridge is unavailable"), { kind: "RuntimeError" });
        }
        const cancel = () => {
          if (typeof globalThis.peltonCancel === "function" && typeof call["call-id"] === "string") {
            globalThis.peltonCancel(call["call-id"]);
          }
        };
        if (signal.aborted) {
          cancel();
        } else {
          signal.addEventListener("abort", cancel, { once: true });
        }
        try {
          return await globalThis.peltonInvoke(JSON.stringify(call));
        } finally {
          signal.removeEventListener("abort", cancel);
        }
      },
      port,
      log,
    });
    const address = await host.listen();
    for (const [name, data] of queuedEvents.splice(0)) {
      host.publish(name, data);
    }
    let closePromise;
    const closeHost = () => {
      if (!closePromise) {
        closePromise = (async () => {
          await host.close();
          if (typeof globalThis.peltonShutdown === "function") {
            globalThis.peltonShutdown();
          }
          await runPromise;
          restoreGlobals();
        })();
      }
      return closePromise;
    };
    globalThis.peltonHostQuit = () => {
      void closeHost().catch((error) => log.error?.("stop WASM web host", { error }));
    };
    return {
      address,
      close: closeHost,
      publish: host.publish,
    };
  } catch (error) {
    await host?.close();
    if (typeof globalThis.peltonShutdown === "function") {
      globalThis.peltonShutdown();
    }
    await runPromise;
    restoreGlobals();
    throw error;
  }

  function restoreGlobals() {
    for (const [name, value] of Object.entries(previous)) {
      if (value === undefined) {
        delete globalThis[name];
      } else {
        globalThis[name] = value;
      }
    }
  }
}

function setSecurityHeaders(response) {
  response.setHeader("X-Content-Type-Options", "nosniff");
  response.setHeader("Referrer-Policy", "no-referrer");
  response.setHeader("X-Frame-Options", "DENY");
}

function sendText(response, status, message) {
  response.writeHead(status, { "Content-Type": "text/plain; charset=utf-8" });
  response.end(message);
}

function sendBridgeError(response, status, kind, message, cause) {
  response.writeHead(status, { "Content-Type": "application/json; charset=utf-8" });
  response.end(JSON.stringify({ kind, message, ...(cause ? { cause } : {}) }) + "\n");
}

function mediaType(value) {
  return typeof value === "string" ? value.split(";", 1)[0].trim().toLowerCase() : "";
}

async function readCall(request) {
  const chunks = [];
  let size = 0;
  for await (const chunk of request) {
    size += chunk.length;
    if (size > MAX_CALL_BODY) {
      throw new RangeError("request body too large");
    }
    chunks.push(chunk);
  }
  const call = JSON.parse(Buffer.concat(chunks).toString("utf8"));
  if (call === null || typeof call !== "object" || Array.isArray(call)) {
    throw new TypeError("call must be an object");
  }
  const allowed = new Set(["call-id", "methodID", "methodName", "args"]);
  for (const key of Object.keys(call)) {
    if (!allowed.has(key)) {
      throw new TypeError(`unknown call field ${key}`);
    }
  }
  return call;
}

function insideRoot(root, target) {
  const relative = path.relative(root, target);
  return relative !== ".." && !relative.startsWith(`..${path.sep}`) && !path.isAbsolute(relative);
}

module.exports = { createWebHost, startWasmWebHost };
