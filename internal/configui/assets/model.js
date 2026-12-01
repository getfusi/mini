const FAST_POLL_MS = { connecting: 1000, logging_in: 1000 };
const SLOW_POLL_MS = 5000;
const MAX_TYPE_DEPTH = 4;

const STATE_LABELS = {
  logging_in: "logging in",
  ready: "ready",
  connecting: "connecting",
  cant_start: "can't start",
  needs_auth: "needs login",
  failed: "failed",
  disabled: "turned off",
};

export function stateLabel(server) {
  return STATE_LABELS[serverStatus(server).kind];
}

export function message(parts, command = "") {
  return { parts: [parts].flat(), command };
}

function code(name) {
  return { code: name };
}

// Each message says what happened, then one next step that works from that state.
export function serverStatus(server) {
  const name = server.name;
  switch (server.state) {
    case "ready":
      if (server.login_revoked !== true) return { kind: "ready", message: message([]) };
      return {
        kind: "needs_auth",
        message: message(`${name} needs a new login: its sign-in was rejected, so agents' calls to it fail. ` +
          "To log in again, run:", `mini auth ${name}`),
      };
    case "logging_in":
      return {
        kind: "logging_in",
        message: message(`Finish logging in to ${name} in your browser. This page updates when you're done.`),
      };
    case "connecting":
      return { kind: connectingKind(server), message: connectingMessage(server) };
    case "needs_auth":
      return {
        kind: "needs_auth",
        message: message(`${name} needs you to log in. This page updates once it connects. To log in, run:`, `mini auth ${name}`),
      };
    case "failed":
      return { kind: "failed", message: failedMessage(server) };
    case "disabled":
      return {
        kind: "disabled",
        message: message([`${name} is turned off. Delete `, code("enabled: false"),
          ` from ${serverFile(server)}; mini starts it within seconds.`]),
      };
    default:
      return { kind: "failed", message: message(`${name} is in a state this page doesn't know. To see it, run:`, "mini status") };
  }
}

const COMMAND_PROBLEMS = { missing: "no such file", not_executable: "it isn't executable" };
const COMMAND_PROBLEMS_ALL = new Set([...Object.keys(COMMAND_PROBLEMS), "not_on_path"]);

// A command mini can't run isn't on its way to connecting, whatever the daemon's state says.
function connectingKind(server) {
  return COMMAND_PROBLEMS_ALL.has(server.command_problem) ? "cant_start" : "connecting";
}

function connectingMessage(server) {
  const { name } = server;
  const command = text(server.command);
  const problem = COMMAND_PROBLEMS[server.command_problem];
  if (command && server.command_problem === "not_on_path") {
    return message(["mini couldn't find ", code(command), ` on its PATH, so ${name} can't start. ` +
      "Install it, or put its full path in ", code("command"), ` in ${serverFile(server)}; mini retries within seconds.`]);
  }
  if (command && problem) {
    return message([`mini couldn't start ${name}: `, code(command), `: ${problem}. Fix `, code("command"),
      ` in ${serverFile(server)}; mini retries within seconds.`]);
  }
  const lastError = text(server.last_error);
  if (lastError) return message(`${name} hasn't connected yet, and mini keeps trying. Last attempt: ${lastError}`);
  if (!server.retrying) return message(`Connecting to ${name}…`);
  return message(`${name} hasn't connected yet, and mini keeps trying. ` +
    "If it doesn't connect within a minute, this shows why:", "mini status");
}

function failedMessage(server) {
  const { name } = server;
  const file = serverFile(server);
  const missing = Array.isArray(server.missing_env) ? server.missing_env.map(text).filter(Boolean) : [];
  if (missing.length > 0) {
    const shellProblem = text(server.shell_profile_error);
    const parts = [`${name} needs ${missing.join(", ")}, which mini was started without; `,
      ...partsFromBackticks(text(server.unset_env_remedy)), "."];
    if (shellProblem) parts.push(` mini couldn't read your shell profile: ${shellProblem}.`);
    return message(parts);
  }
  if (server.untrusted) {
    return message([`An agent added ${name}, so mini won't start it until you trust it. Delete the `, code("agent_added"),
      ` line from ${file}; mini starts it within seconds.`]);
  }
  if (server.unreadable) return message(`mini can't read ${file}. Fix it; mini picks it up within seconds.`);
  return message(`mini couldn't start ${name}. To see why, run:`, "mini status");
}

function partsFromBackticks(remedy) {
  return codeSpans(remedy).map((span) => (span.code ? code(span.text) : span.text));
}

function serverFile(server) {
  return text(server.config_file) || `${server.name}'s server file`;
}

// Every state keeps polling, so a fix or an edit made in the terminal shows up without a reload.
export function pollDelay(server) {
  if (server.state === "ready" || server.retrying) return SLOW_POLL_MS;
  return FAST_POLL_MS[server.state] ?? SLOW_POLL_MS;
}

// The same rule as mini's config.ValidServerName, so a link's server name is shown only when it could be one.
const SERVER_NAME = /^_?[a-zA-Z0-9-]+(_[a-zA-Z0-9-]+)*$/;

export function isServerName(name) {
  return typeof name === "string" && SERVER_NAME.test(name);
}

function reopenMessage(happened, name) {
  if (isServerName(name)) return message(`${happened} To open this page again, run:`, `mini config ${name}`);
  return message([`${happened} To open this page again, run `, code("mini config"),
    " followed by the server's name. To see your servers, run:"], "mini ls");
}

function expiredMessage(name) {
  return reopenMessage("This page's session has ended.", name);
}

// A restarted mini listens on a new port, so the open page can't reach it either.
function unreachableMessage(name) {
  return reopenMessage("mini isn't reachable. It may have stopped or restarted.", name);
}

export function errorMessage(err, name) {
  if (err?.code === "session_expired") return expiredMessage(name);
  if (err instanceof TypeError) return unreachableMessage(name);
  return message(text(err?.message) || "Something went wrong.", text(err?.command));
}

export function serverTools(server) {
  if (!Array.isArray(server.tools)) return [];
  return server.tools.filter((t) => isObject(t) && typeof t.name === "string").map((t) => toolView(t, text(server.name)));
}

// The title is the one a row shows, so the filter matches and ranks what the user reads.
function toolView(tool, server) {
  const annotations = isObject(tool.annotations) ? tool.annotations : {};
  return {
    name: tool.name,
    title: displayTitle(text(tool.title) || text(annotations.title), server),
    description: text(tool.description),
    annotations,
    kind: toolKind(annotations),
    inputSchema: tool.inputSchema,
    outputSchema: tool.outputSchema,
    hidden: tool.hidden === true,
  };
}

// MCP (2026-07-28) defaults destructiveHint to true for a tool that isn't read-only, but many servers
// mark ordinary writes readOnlyHint false and say nothing more, so only an explicit destructiveHint
// counts, and a tool that gives neither hint is left unlabelled.
export function toolKind(a) {
  if (typeof a.readOnlyHint !== "boolean" && typeof a.destructiveHint !== "boolean") return "unlabelled";
  if (a.destructiveHint === true) return "destructive";
  return a.readOnlyHint === true ? "read" : "write";
}

// The tool's section already says what kind it is, so a row adds only what the server says is deprecated.
export function toolBadges(tool) {
  const deprecation = deprecationNote(tool.description);
  if (!deprecation || tool.title.toLowerCase().includes("deprecated")) return [];
  return [{ label: "Deprecated", tone: "plain", tip: `From the tool's description: ${deprecation}` }];
}

const DEPRECATED_OPENING = /^(deprecated|legacy[- ]only)\b/i;
const DEPRECATED_LABEL = /^(deprecated|legacy[- ]only)\s*[:\u2014\u2013-]/i;

// Only a description that opens by saying so, or a sentence labelled "Deprecated:", counts: words like
// "legacy IDs" or advice to use another tool say nothing about this one.
export function deprecationNote(description) {
  const sentences = previewText(description).replaceAll("`", "").split(/(?<=[.!?])\s+/);
  if (DEPRECATED_OPENING.test(sentences[0])) return sentences[0];
  return sentences.find((sentence) => DEPRECATED_LABEL.test(sentence)) ?? "";
}

// Markdown marks and line breaks read as noise squeezed into two lines, so they become plain spaced text.
export function previewText(description) {
  return description
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/^\s*(#+|>|[-*+]|\d+\.)\s+/gm, "")
    .replace(/\*\*|__/g, "")
    .replace(/\s+/g, " ")
    .trim();
}

// Servers often prefix every title with their own name, which the page's heading already shows.
export function displayTitle(title, server) {
  if (server === "") return title;
  const prefix = `${server.toLowerCase()}:`;
  return title.toLowerCase().startsWith(prefix) ? title.slice(prefix.length).trim() : title;
}

export function codeSpans(text) {
  return text.split(/(`[^`\n]+`)/).filter((part) => part !== "").map((part) =>
    /^`[^`\n]+`$/.test(part) ? { text: part.slice(1, -1), code: true } : { text: part, code: false });
}

export function plural(n, one, many = `${one}s`) {
  return n === 1 ? one : many;
}

export function toggled(names, name) {
  const next = new Set(names);
  if (!next.delete(name)) next.add(name);
  return next;
}

export function without(names, name) {
  const next = new Set(names);
  next.delete(name);
  return next;
}

const UNLISTED = ["allOf", "anyOf", "oneOf", "$ref", "patternProperties"];

// schemaFields reads only direct properties, so these schemas can still take arguments it doesn't list.
export function hasUnlistedFields(schema) {
  if (!isObject(schema)) return false;
  const open = schema.additionalProperties !== undefined && schema.additionalProperties !== false;
  return open || UNLISTED.some((key) => key in schema);
}

export function schemaFields(schema) {
  if (!isObject(schema) || !isObject(schema.properties)) return [];
  const required = new Set(Array.isArray(schema.required) ? schema.required : []);
  return Object.entries(schema.properties).map(([name, prop]) => schemaField(name, prop, required.has(name)));
}

function schemaField(name, prop, required) {
  const p = isObject(prop) ? prop : {};
  return {
    name,
    type: typeLabel(p, 0),
    required,
    description: text(p.description),
    values: allowedValues(p),
    defaultValue: "default" in p ? formatValue(p.default) : null,
  };
}

// An array of enum values lists them on its items.
function allowedValues(p) {
  const values = Array.isArray(p.enum) ? p.enum : isObject(p.items) && Array.isArray(p.items.enum) ? p.items.enum : [];
  return values.map(formatValue);
}

function typeLabel(prop, depth) {
  if (!isObject(prop)) return "any";
  if (depth > MAX_TYPE_DEPTH) return "…";
  if ("const" in prop) return formatValue(prop.const);
  if (Array.isArray(prop.type)) return prop.type.map((t) => primitiveLabel(prop, t, depth)).join(" | ");
  if (typeof prop.type === "string") return primitiveLabel(prop, prop.type, depth);
  const union = prop.anyOf ?? prop.oneOf;
  if (Array.isArray(union)) return union.map((p) => typeLabel(p, depth + 1)).join(" | ");
  if (Array.isArray(prop.enum)) return "enum";
  // Pydantic types a model-valued field as a $ref, wrapped in a one-element allOf when it adds a description.
  if (typeof prop.$ref === "string") return prop.$ref.split("/").pop() || "object";
  if (Array.isArray(prop.allOf) && prop.allOf.length === 1) return typeLabel(prop.allOf[0], depth + 1);
  return "any";
}

function primitiveLabel(prop, type, depth) {
  if (type !== "array") return String(type);
  const item = typeLabel(prop.items, depth + 1);
  return item.includes(" | ") ? `(${item})[]` : `${item}[]`;
}

function formatValue(value) {
  return JSON.stringify(value) ?? String(value);
}

export function formatSchema(schema) {
  return JSON.stringify(schema, null, 2);
}

function text(value) {
  return typeof value === "string" ? value : "";
}

function isObject(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
