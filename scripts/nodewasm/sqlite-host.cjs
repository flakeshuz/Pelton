"use strict";

const { DatabaseSync } = require("node:sqlite");

const databases = new Map();
const queries = new Map();
let nextDatabaseID = 1;
let nextQueryID = 1;

function decodeArgument(argument) {
  switch (argument.type) {
    case "null":
      return null;
    case "int64":
      return BigInt(argument.value);
    case "float64":
      return Number(argument.value);
    case "bool":
    case "string":
    case "time":
      return argument.plain;
    case "blob":
      return Uint8Array.from(Buffer.from(argument.value ?? "", "base64"));
    default:
      throw new TypeError(`Unsupported SQLite argument type: ${argument.type}`);
  }
}

function encodeValue(value) {
  if (typeof value === "bigint") {
    return { type: "int64", value: value.toString() };
  }
  if (value instanceof Uint8Array) {
    return { type: "blob", value: Buffer.from(value).toString("base64") };
  }
  return value;
}

function encodeError(error) {
  return JSON.stringify({ error: error instanceof Error ? error.message : String(error) });
}

const host = {
  open(databasePath) {
    const database = new DatabaseSync(databasePath);
    try {
      if (typeof globalThis.peltonRegexp !== "function") {
        throw new Error("Go regexp callback is unavailable");
      }
      database.function(
        "regexp",
        { deterministic: true },
        (pattern, value) =>
          globalThis.peltonRegexp(
            typeof pattern === "string" ? pattern : "",
            typeof value === "string" ? value : "",
          ),
      );
      database.exec(
        "PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 15000",
      );
    } catch (error) {
      database.close();
      throw error;
    }
    const id = nextDatabaseID++;
    databases.set(id, database);
    return id;
  },

  exec(id, query, encodedArguments) {
    const database = databases.get(id);
    if (!database) {
      return encodeError(new Error("SQLite connection is closed"));
    }
    try {
      const args = JSON.parse(encodedArguments).map(decodeArgument);
      let result;
      if (args.length === 0) {
        database.exec(query);
        result = database.prepare("SELECT changes() AS changes, last_insert_rowid() AS lastInsertRowid").get();
      } else {
        const statement = database.prepare(query);
        statement.setReadBigInts(true);
        result = statement.run(...args);
      }
      return JSON.stringify({
        changes: Number(result.changes),
        lastInsertRowid: String(result.lastInsertRowid ?? 0),
      });
    } catch (error) {
      return encodeError(error);
    }
  },

  query(id, query, encodedArguments) {
    const database = databases.get(id);
    if (!database) {
      return encodeError(new Error("SQLite connection is closed"));
    }
    try {
      const args = JSON.parse(encodedArguments).map(decodeArgument);
      const statement = database.prepare(query);
      statement.setReadBigInts(true);
      statement.setReturnArrays(true);
      const iterator = statement.iterate(...args);
      const queryID = nextQueryID++;
      queries.set(queryID, { databaseID: id, iterator });
      return JSON.stringify({
        queryId: queryID,
        columns: statement.columns().map((column) => column.name),
      });
    } catch (error) {
      return encodeError(error);
    }
  },

  next(databaseID, queryID) {
    const active = queries.get(queryID);
    if (!active || active.databaseID !== databaseID) {
      return encodeError(new Error("SQLite query is closed"));
    }
    try {
      const result = active.iterator.next();
      if (result.done) {
        active.iterator.return?.();
        queries.delete(queryID);
        return JSON.stringify({ done: true });
      }
      return JSON.stringify({ row: result.value.map(encodeValue) });
    } catch (error) {
      queries.delete(queryID);
      return encodeError(error);
    }
  },

  closeQuery(databaseID, queryID) {
    const active = queries.get(queryID);
    if (active && active.databaseID !== databaseID) {
      return encodeError(new Error("SQLite query belongs to another connection"));
    }
    active?.iterator.return?.();
    queries.delete(queryID);
    return JSON.stringify({});
  },

  close(id) {
    const database = databases.get(id);
    if (!database) {
      return JSON.stringify({});
    }
    try {
      database.close();
      databases.delete(id);
      return JSON.stringify({});
    } catch (error) {
      return encodeError(error);
    }
  },
};

globalThis.peltonSQLite = host;
module.exports = host;
