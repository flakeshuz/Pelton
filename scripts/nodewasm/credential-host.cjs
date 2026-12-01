"use strict";

const childProcess = require("node:child_process");

function createCredentialHost({
  helperPath,
  pythonPath = process.env.PELTON_PYTHON || "python",
  platform = process.platform,
  spawnSync = childProcess.spawnSync,
}) {
  function invoke(operation, service, name, value) {
    if (platform !== "win32") {
      return operation === "get" || operation === "delete"
        ? { found: false }
        : { error: "Windows Credential Manager is unavailable on this platform" };
    }
    if (typeof helperPath !== "string" || helperPath.length === 0) {
      return { error: "Windows Credential Manager helper is unavailable" };
    }
    const result = spawnSync(pythonPath, [helperPath], {
      input: JSON.stringify({ operation, service, name, value }),
      encoding: "utf8",
      windowsHide: true,
      maxBuffer: 16 * 1024,
    });
    if (result.error) {
      return { error: `could not start the credential helper: ${result.error.message}` };
    }
    if (result.status !== 0) {
      return { error: `credential helper exited with status ${result.status}` };
    }
    try {
      const response = JSON.parse(result.stdout);
      if (!response || typeof response !== "object" || Array.isArray(response)) {
        return { error: "credential helper returned an invalid response" };
      }
      if (response.error !== undefined && typeof response.error !== "string") {
        return { error: "credential helper returned an invalid error" };
      }
      if (response.found !== undefined && typeof response.found !== "boolean") {
        return { error: "credential helper returned an invalid presence flag" };
      }
      if (response.value !== undefined && typeof response.value !== "string") {
        return { error: "credential helper returned an invalid value" };
      }
      return response;
    } catch {
      return { error: "credential helper returned invalid JSON" };
    }
  }

  return {
    get: (service, name) => JSON.stringify(invoke("get", service, name)),
    set: (service, name, value) => JSON.stringify(invoke("set", service, name, value)),
    delete: (service, name) => JSON.stringify(invoke("delete", service, name)),
  };
}

module.exports = { createCredentialHost };
