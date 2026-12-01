"use strict";

const childProcess = require("node:child_process");
const path = require("node:path");
const { startWasmWebHost } = require("./web-host.cjs");

async function main() {
  const root = path.resolve(__dirname, "../..");
  const goRoot = process.env.GOROOT || childProcess.execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim();
  const host = await startWasmWebHost({
    assetsDir: path.join(root, "frontend", "dist"),
    wasmExecPath: path.join(goRoot, "lib", "wasm", "wasm_exec.js"),
    wasmPath: process.env.PELTON_WEB_WASM || path.join(root, "build", "wasm", "pelton.wasm"),
    sqliteHostPath: path.join(__dirname, "sqlite-host.cjs"),
    port: Number(process.env.PELTON_WEB_PORT || 8086),
  });

  console.log(`Pelton web: ${host.address.url}`);
  const stop = () => {
    void host.close().catch((error) => {
      console.error("Pelton web: shutdown failed", error);
      process.exitCode = 1;
    });
  };
  process.once("SIGINT", stop);
  process.once("SIGTERM", stop);
}

main().catch((error) => {
  console.error("Pelton web:", error);
  process.exitCode = 1;
});
