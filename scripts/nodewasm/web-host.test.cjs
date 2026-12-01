"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");

const { createWebHost } = require("./web-host.cjs");

async function setup(t, invoke = async () => ({ ok: true })) {
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), "pelton-web-host-"));
  const assets = path.join(directory, "assets");
  await fs.mkdir(assets);
  await fs.writeFile(path.join(assets, "index.html"), "<html><head></head><body></body></html>");
  await fs.mkdir(path.join(assets, "assets"));
  await fs.writeFile(path.join(assets, "assets", "app.js"), "export const app = true;");
  const host = createWebHost({ assetsDir: assets, invoke, port: 0 });
  const address = await host.listen();
  t.after(async () => {
    await host.close();
    await fs.rm(directory, { recursive: true, force: true });
  });
  const index = await fetch(address.url);
  const cookie = index.headers.get("set-cookie").split(";", 1)[0];
  return { address, assets, cookie, directory, host };
}

function requestHeaders(cookie, origin, extra = {}) {
  return {
    Cookie: cookie,
    Origin: origin,
    "X-Pelton-Request": "1",
    ...extra,
  };
}

function rawPost(address, headers, body) {
  return new Promise((resolve, reject) => {
    const request = http.request({
      hostname: address.host,
      port: address.port,
      path: "/__pelton/call",
      method: "POST",
      headers: { "Content-Type": "application/json", ...headers },
    }, (response) => {
      response.resume();
      response.on("end", () => resolve(response));
    });
    request.on("error", reject);
    request.end(body);
  });
}

test("serves the marked entrypoint and local assets", async (t) => {
  const { address } = await setup(t);
  const index = await fetch(address.url);
  assert.equal(index.status, 200);
  assert.match(await index.text(), /<meta name="pelton-runtime" content="web"><\/head>/);
  assert.match(index.headers.get("set-cookie"), /HttpOnly/);
  assert.match(index.headers.get("set-cookie"), /SameSite=Strict/);
  assert.equal(index.headers.get("x-content-type-options"), "nosniff");

  const asset = await fetch(new URL("assets/app.js", address.url));
  assert.equal(asset.status, 200);
  assert.equal(asset.headers.get("content-type"), "text/javascript; charset=utf-8");
  assert.equal(await asset.text(), "export const app = true;");
});

test("requires the exact loopback host, origin, marker, and session", async (t) => {
  const { address, cookie } = await setup(t);
  const origin = new URL(address.url).origin;
  const callURL = new URL("__pelton/call", address.url);
  const body = JSON.stringify({ methodID: 7, args: [] });

  for (const [name, headers, expected] of [
    ["wrong host", { ...requestHeaders(cookie, origin), Host: "attacker.invalid" }, 421],
    ["wrong origin", requestHeaders(cookie, "http://attacker.invalid"), 403],
    ["missing marker", { Cookie: cookie, Origin: origin }, 403],
    ["missing session", { "X-Pelton-Request": "1", Origin: origin }, 401],
  ]) {
    await t.test(name, async () => {
      const response = expected === 421
        ? await rawPost(address, headers, body)
        : await fetch(callURL, {
          method: "POST",
          headers: { "Content-Type": "application/json", ...headers },
          body,
        });
      assert.equal(response.status ?? response.statusCode, expected);
    });
  }
});

test("validates and dispatches binding calls", async (t) => {
  const calls = [];
  const { address, cookie } = await setup(t, async (call) => {
    calls.push(call);
    return { answer: 42 };
  });
  const origin = new URL(address.url).origin;
  const response = await fetch(new URL("__pelton/call", address.url), {
    method: "POST",
    headers: requestHeaders(cookie, origin, { "Content-Type": "application/json" }),
    body: JSON.stringify({ "call-id": "r1", methodID: 9, args: [{ id: 3 }] }),
  });
  assert.equal(response.status, 200);
  assert.deepEqual(await response.json(), { answer: 42 });
  assert.equal(calls.length, 1);
  assert.equal(calls[0]["call-id"], "r1");
  assert.deepEqual(calls[0].args, [{ id: 3 }]);

  const invalid = await fetch(new URL("__pelton/call", address.url), {
    method: "POST",
    headers: requestHeaders(cookie, origin, { "Content-Type": "application/json" }),
    body: JSON.stringify({ methodID: 9, methodName: "Both", args: [] }),
  });
  assert.equal(invalid.status, 400);
  assert.equal((await invalid.json()).kind, "TypeError");
});

test("maps binding errors and streams local events", async (t) => {
  const { address, cookie, host } = await setup(t, async () => {
    throw Object.assign(new Error("binding failed"), { kind: "RuntimeError" });
  });
  const origin = new URL(address.url).origin;
  const failed = await fetch(new URL("__pelton/call", address.url), {
    method: "POST",
    headers: requestHeaders(cookie, origin, { "Content-Type": "application/json" }),
    body: JSON.stringify({ methodName: "Example", args: [] }),
  });
  assert.equal(failed.status, 500);
  assert.equal((await failed.json()).message, "binding failed");

  const eventURL = new URL("__pelton/events", address.url);
  const eventResponse = await new Promise((resolve, reject) => {
    const request = http.get(eventURL, { headers: { Cookie: cookie, Origin: origin } }, resolve);
    request.once("error", reject);
  });
  t.after(() => eventResponse.destroy());
  const eventData = new Promise((resolve) => {
    eventResponse.on("data", (chunk) => {
      const text = chunk.toString();
      if (text.includes('"name":"sync:state"')) {
        resolve(text);
      }
    });
  });
  host.publish("sync:state", { running: true });
  assert.match(await eventData, /"running":true/);
});

test("does not serve assets through symlinks outside the asset root", async (t) => {
  const { address, assets, directory } = await setup(t);
  const secret = path.join(directory, "private.txt");
  await fs.writeFile(secret, "must not be served");
  await fs.symlink(secret, path.join(assets, "assets", "leak.txt"));

  const response = await fetch(new URL("assets/leak.txt", address.url));
  assert.equal(response.status, 404);
});

test("rejects hosts that are not IPv4 loopback", () => {
  assert.throws(() => createWebHost({
    assetsDir: os.tmpdir(),
    invoke: async () => null,
    host: "0.0.0.0",
  }), /IPv4 loopback/);
});
