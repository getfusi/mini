import { test } from "vitest";
import assert from "node:assert/strict";
import { errorMessage } from "./error_copy.ts";
import { serverStatus, signInOutcome, stateLabel, configProblemMessage } from "./server_status.ts";
import { messageText } from "../testing/message_text.ts";

test("serverStatus says what happened and one next step for each state", () => {
  const file = "/home/u/.mini/servers/linear.yaml";
  const oneRemedy = "export LINEAR_KEY and run `mini daemon restart`, or write it into " + file;
  const cases = [
    [{ state: "ready" }, "ready", ""],
    [
      { state: "logging_in" },
      "logging_in",
      "Finish logging in to linear in your browser. This page updates when you're done.",
    ],
    [{ state: "connecting" }, "connecting", "Connecting to linear…"],
    [
      { state: "connecting", retrying: true },
      "connecting",
      "linear hasn't connected yet, and mini keeps trying. If it doesn't connect within a minute, this shows why:\n$ mini status",
    ],
    [
      { state: "connecting", retrying: true, last_error: "connect: 502 Bad Gateway" },
      "connecting",
      "linear hasn't connected yet, and mini keeps trying. Last attempt: connect: 502 Bad Gateway",
    ],
    [
      { state: "connecting", command: "/opt/linear-mcp", command_problem: "missing" },
      "cant_start",
      `mini couldn't start linear: \`/opt/linear-mcp\`: no such file. Fix \`command\` in ${file}; mini retries within seconds.`,
    ],
    [
      { state: "connecting", command: "npx", command_problem: "not_on_path" },
      "cant_start",
      `mini couldn't find \`npx\` on its PATH, so linear can't start. Install it, or put its full path in \`command\` in ${file}; mini retries within seconds.`,
    ],
    [
      { state: "connecting", command: "/opt/linear-mcp", command_problem: "not_executable" },
      "cant_start",
      `mini couldn't start linear: \`/opt/linear-mcp\`: it isn't executable. Fix \`command\` in ${file}; mini retries within seconds.`,
    ],
    [
      { state: "needs_login" },
      "needs_login",
      "linear needs you to log in. This page updates once it connects. To log in, run:\n$ mini login linear",
    ],
    [
      { state: "needs_token" },
      "needs_token",
      `linear needs a token before it can connect. Create one on its website and add it to ${file}. This page updates once it connects. [See how to add a token](https://mini.getfusi.com/docs/logins/#tokens-and-api-keys)`,
    ],
    [
      { state: "failed", missing_env: ["LINEAR_KEY"], unset_env_remedy: oneRemedy },
      "failed",
      `linear needs LINEAR_KEY, which mini was started without; ${oneRemedy}.`,
    ],
    [
      {
        state: "failed",
        missing_env: ["LINEAR_KEY"],
        unset_env_remedy: oneRemedy,
        shell_profile_error: "/bin/zsh timed out after 10s",
      },
      "failed",
      `linear needs LINEAR_KEY, which mini was started without; ${oneRemedy}. mini couldn't read your shell profile: /bin/zsh timed out after 10s.`,
    ],
    [
      {
        state: "failed",
        missing_env: ["A", "B"],
        unset_env_remedy: "export A B and run `mini daemon restart`, or write them into " + file,
      },
      "failed",
      `linear needs A, B, which mini was started without; export A B and run \`mini daemon restart\`, or write them into ${file}.`,
    ],
    [
      { state: "failed", untrusted: true },
      "failed",
      `An agent added linear, so mini won't start it until you trust it. Delete the \`agent_added\` line from ${file}; mini starts it within seconds.`,
    ],
    [
      { state: "failed", unreadable: true },
      "failed",
      "linear's settings file has a mistake, so linear isn't running. Fix `linear.yaml`. mini picks it up within seconds.",
    ],
    [{ state: "failed" }, "failed", "mini couldn't start linear. To see why, run:\n$ mini status"],
    [
      { state: "disabled" },
      "disabled",
      `linear is turned off. Delete \`enabled: false\` from ${file}; mini starts it within seconds.`,
    ],
    [{ state: "rebooting" }, "failed", "linear is in a state this page doesn't know. To see it, run:\n$ mini status"],
  ];
  for (const [fields, kind, message] of cases) {
    const server = { name: "linear", config_file: file, ...fields };
    const status = serverStatus(server);
    assert.deepEqual([status.kind, messageText(status.message)], [kind, message], JSON.stringify(fields));
  }
});

test("No state's prose shows a backtick: commands and names are parts of their own", () => {
  const states = [
    { state: "ready", login_revoked: true },
    { state: "needs_login" },
    { state: "connecting", command: "npx", command_problem: "not_on_path" },
    { state: "connecting", command: "/opt/linear-mcp", command_problem: "missing" },
    { state: "connecting", retrying: true },
    {
      state: "failed",
      missing_env: ["A"],
      unset_env_remedy: "export A and run `mini daemon restart`, or write it into f",
    },
    { state: "failed", untrusted: true },
    { state: "failed" },
    { state: "disabled" },
    { state: "rebooting" },
  ];
  for (const fields of states) {
    const { parts } = serverStatus({ name: "linear", ...fields }).message;
    assert.ok(
      parts.every((p) => (typeof p === "string" ? !p.includes("`") : !p.code.includes("`"))),
      JSON.stringify(parts),
    );
  }
});

test("Every message with a command leads into it with a colon, since the page shows the command on its own line", () => {
  const states = [
    { state: "ready", login_revoked: true },
    { state: "logging_in" },
    { state: "connecting" },
    { state: "connecting", retrying: true },
    { state: "connecting", last_error: "boom" },
    { state: "connecting", command: "npx", command_problem: "not_on_path" },
    { state: "needs_login" },
    { state: "failed" },
    { state: "failed", untrusted: true },
    { state: "failed", unreadable: true },
    { state: "failed", missing_env: ["A"], unset_env_remedy: "export A" },
    { state: "disabled" },
    { state: "rebooting" },
  ];
  const messages = [
    ...states.map((fields) => serverStatus({ name: "linear", ...fields }).message),
    ...["linear", ""].flatMap((name) => [
      errorMessage({ code: "session_expired" }, name),
      errorMessage(new TypeError("x"), name),
    ]),
  ];
  const withCommand = messages.filter((m) => m.command);
  assert.ok(withCommand.length >= 8, `only ${withCommand.length} messages carry a command`);
  for (const m of withCommand) assert.match(messageText(m), /:\n\$ /, messageText(m));
});

test("serverStatus names the server file in words when the view has no path", () => {
  assert.match(messageText(serverStatus({ name: "linear", state: "disabled" }).message), /from linear's server file;/);
});

test("no state's message carries agent-facing wording", () => {
  for (const state of ["logging_in", "connecting", "needs_login", "needs_token", "failed", "disabled", "rebooting"]) {
    assert.doesNotMatch(messageText(serverStatus({ name: "x", state }).message), /ask the user/i, state);
  }
});

test("stateLabel reads as words, and an unknown state as failed", () => {
  assert.equal(stateLabel({ name: "linear", state: "needs_login" }), "needs login");
  assert.equal(stateLabel({ name: "linear", state: "needs_token" }), "needs token");
  assert.equal(stateLabel({ name: "linear", state: "disabled" }), "turned off");
  assert.equal(
    stateLabel({ name: "linear", state: "connecting", command: "npx", command_problem: "not_on_path" }),
    "can't start",
    "a command mini can't run must not read as connecting",
  );
  assert.equal(stateLabel({ name: "linear", state: "rebooting" }), "failed");
});

test("A ready server whose login was rejected needs a new login, with the same remedy as mini status", () => {
  const server = { name: "linear", state: "ready", login_revoked: true, tools: [] };
  assert.equal(serverStatus(server).kind, "needs_login");
  assert.equal(
    messageText(serverStatus(server).message),
    "linear needs a new login: its login was rejected, so agents' calls to it fail. To log in again, run:\n$ mini login linear",
  );
  assert.equal(stateLabel(server), "needs login");
  assert.equal(serverStatus({ ...server, login_revoked: false }).kind, "ready");
});

test("a mistake in the settings file says what still applies, and that the tools work only when they do", () => {
  const file = "/home/u/.mini/servers/linear.yaml";
  const cases = [
    [
      { state: "ready", config_file: file, config_problem: { only_trimming_rules: true, rule: "get_item" } },
      "invalid config",
      "linear's trimming rules have a mistake, so mini isn't using them. Its tools still work. Fix the `get_item` rule in `linear.yaml`.",
    ],
    [
      {
        state: "ready",
        config_file: file,
        config_problem: { only_trimming_rules: true, rule: "get_item", uses_previous: true },
      },
      "invalid config",
      "linear's trimming rules have a mistake, so mini is still using the previous ones. Its tools still work. Fix the `get_item` rule in `linear.yaml`.",
    ],
    [
      { state: "ready", login_revoked: true, config_file: file, config_problem: { only_trimming_rules: true } },
      "needs login",
      "linear's trimming rules have a mistake, so mini isn't using them. Fix them in `linear.yaml`.",
    ],
    [
      { state: "disabled", config_problem: { only_trimming_rules: true, rule: "get_item" } },
      "turned off",
      "linear's trimming rules have a mistake, so mini isn't using them. Fix the `get_item` rule in linear's server file.",
    ],
    [
      { state: "ready", config_file: file, config_problem: { uses_previous: true } },
      "invalid config",
      "linear's settings file has a mistake, so mini is still using the previous settings. Its tools still work. Fix `linear.yaml`.",
    ],
    [
      { state: "failed", config_file: file, config_problem: { uses_previous: true } },
      "failed",
      "linear's settings file has a mistake, so mini is still using the previous settings. Fix `linear.yaml`.",
    ],
  ];
  for (const [fields, label, want] of cases) {
    const server = { name: "linear", ...fields };
    assert.deepEqual(
      [stateLabel(server), messageText(configProblemMessage(server, server.config_problem))],
      [label, want],
    );
  }
});

test("a connect that fails after the sign-in is a failure, so the page shows the server's notice instead of the greeting", () => {
  const failing = [
    { name: "linear", state: "failed" },
    { name: "linear", state: "needs_login" },
    { name: "linear", state: "connecting", retrying: true },
    { name: "linear", state: "connecting", last_error: "connection refused" },
    { name: "linear", state: "connecting", command: "npx", command_problem: "not_on_path" },
  ];
  for (const server of failing) assert.equal(signInOutcome(server), "failed", JSON.stringify(server));
  assert.equal(signInOutcome(null), "loading");
  assert.equal(signInOutcome({ name: "linear", state: "connecting" }), "loading");
  assert.equal(signInOutcome({ name: "linear", state: "logging_in" }), "loading");
  assert.equal(signInOutcome({ name: "linear", state: "ready", tools: [] }), "ready");
});
