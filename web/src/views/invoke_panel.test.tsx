import { render, screen, waitFor, within } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { useState } from "preact/hooks";
import { expect, test } from "vitest";
import { useToolRuns } from "../hooks/tool_runs.ts";
import { serverTools } from "../model/tools.ts";
import { callResult, fakeAPI, readyServer, type ToolSpec } from "../testing/fake_api.ts";
import { InvokePanel } from "./invoke_panel.tsx";

// The panel as a row shows it, with its runs kept above it, and a way to fold the row away and back.
function Row({ spec }: { readonly spec: ToolSpec }) {
  const runs = useToolRuns();
  const [shown, setShown] = useState(true);
  const [tool] = serverTools(LINEAR(spec));
  if (!tool) return null;
  return (
    <div id="row">
      <button type="button" onClick={() => setShown(!shown)}>
        Fold
      </button>
      {shown && <InvokePanel server="linear" tool={tool} idPrefix="row" run={runs(tool)} />}
    </div>
  );
}

const deleteIssue: ToolSpec = {
  name: "delete_issue",
  annotations: { destructiveHint: true },
  inputSchema: { properties: { id: { type: "string" } }, required: ["id"] },
};

const LINEAR = (spec: ToolSpec) => readyServer("linear", [spec]);

async function openPanel(spec: ToolSpec) {
  const api = fakeAPI(LINEAR(spec));
  const user = userEvent.setup();
  render(<Row spec={spec} />);
  await user.click(screen.getByText("Try it"));
  return { api, user };
}

test("Run with a required argument left out names it on its field, focuses it, and asks nothing", async () => {
  const { user } = await openPanel(deleteIssue);
  await user.click(screen.getByRole("button", { name: "Run delete_issue" }));
  const field = screen.getByRole("textbox", { name: /id/ });
  expect(screen.getByText("id is required.").id).toBe(field.getAttribute("aria-describedby"));
  expect(field.getAttribute("aria-invalid")).toBe("true");
  await waitFor(() => expect(document.activeElement).toBe(field));
  expect(screen.queryByRole("alertdialog")).toBeNull();
  await user.type(field, "I");
  expect(screen.queryByText("id is required.")).toBeNull();
});

test("a destructive tool asks first, with focus on Cancel, the form locked and the arguments it will send", async () => {
  const { api, user } = await openPanel(deleteIssue);
  await user.type(screen.getByRole("textbox", { name: /id/ }), "ISS-1");
  await user.click(screen.getByRole("button", { name: "Run delete_issue" }));
  const dialog = screen.getByRole("alertdialog", { name: /delete_issue says it can delete or overwrite data/ });
  await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" })));
  expect(within(dialog).getByText('{ "id": "ISS-1" }', { normalizer: (t) => t.replace(/\s+/g, " ") })).toBeTruthy();
  expect(screen.getByRole("textbox", { name: /id/ }).closest("fieldset")?.disabled).toBe(true);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(screen.getByRole("textbox", { name: /id/ }).closest("fieldset")?.disabled).toBe(false);
  expect(api.paths()).not.toContain("/api/call");
});

test("Run it calls the tool and shows what an agent gets, beside what the server sent", async () => {
  const { api, user } = await openPanel({ ...deleteIssue, annotations: { readOnlyHint: false } });
  api.queue("/api/call", {
    agent: { content: [{ type: "text", text: '{"id":"ISS-1"}' }] },
    raw: { content: [{ type: "text", text: "the whole reply" }] },
    raw_tokens: 40,
    agent_tokens: 10,
  });
  await user.type(screen.getByRole("textbox", { name: /id/ }), "ISS-1");
  await user.click(screen.getByRole("button", { name: "Run delete_issue" }));
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "Run it" })));
  await user.keyboard("{Enter}");
  expect(await screen.findByRole("heading", { name: "What an agent gets" })).toBeTruthy();
  expect(api.requests.find((r) => r.path === "/api/call")?.body).toEqual({
    tool: "delete_issue",
    arguments: { id: "ISS-1" },
  });
  expect(screen.getByText("The server sent ≈ 40 tokens; an agent gets ≈ 10 (75% less).")).toBeTruthy();
  expect(screen.getByText("text block, shown parsed")).toBeTruthy();
});

test("a running call keeps Run in place but inert, and Cancel aborts it and says it may have run", async () => {
  const { api, user } = await openPanel({ name: "slow", annotations: { readOnlyHint: true } });
  api.queue(
    "/api/call",
    (request: { signal: AbortSignal | null }) =>
      new Promise((_, reject) => {
        request.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
      }),
  );
  await user.click(screen.getByRole("button", { name: "Run slow" }));
  expect(screen.getByRole("status").textContent).toBe("Running…");
  expect(screen.getByRole("button", { name: "Run slow" }).getAttribute("aria-disabled")).toBe("true");
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect((await screen.findByRole("alert")).textContent).toBe(
    "Cancelled. slow may already have run on the server; check before running it again.",
  );
  expect(screen.getByRole("button", { name: "Run slow" }).getAttribute("aria-disabled")).toBe("false");
});

test("a fold reopened on a finished call opens itself, and one closed after it stays closed", async () => {
  const { api, user } = await openPanel({ name: "get", annotations: { readOnlyHint: true } });
  api.queue("/api/call", callResult({ content: [] }));
  await user.click(screen.getByRole("button", { name: "Run get" }));
  await screen.findByRole("heading", { name: "What an agent gets" });
  await user.click(screen.getByRole("button", { name: "Fold" }));
  await user.click(screen.getByRole("button", { name: "Fold" }));
  const fold = screen.getByText("Try it").closest("details");
  expect(fold?.open).toBe(true);
  await user.click(screen.getByText("Try it"));
  expect(fold?.open).toBe(false);
  await user.click(screen.getByRole("button", { name: "Run get" }));
  expect(fold?.open).toBe(false);
});

test("a tool disabled for agents runs as the user, and its result is what an agent would get", async () => {
  const { user } = await openPanel({ name: "a", permission: "disabled", annotations: { readOnlyHint: true } });
  expect(screen.getByText("Disabled for agents: this runs as you.")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Run a" }));
  expect(await screen.findByRole("heading", { name: "What an agent would get if enabled" })).toBeTruthy();
});

test("every argument gets a labelled field, a name with a space included, but mini's own __mini doesn't", async () => {
  await openPanel({
    name: "search",
    inputSchema: {
      properties: {
        "my arg": { type: "string", description: "Free text" },
        n: { type: "integer" },
        __mini: { type: "object" },
      },
      required: ["my arg"],
    },
  });
  expect(screen.getByRole("textbox", { name: /my arg/ }).id).toMatch(/^row-arg-\d+$/);
  expect(screen.getByRole("textbox", { name: /^n/ })).toBeTruthy();
  expect(screen.queryByText("__mini")).toBeNull();
  expect(screen.getByText("Free text")).toBeTruthy();
  expect(screen.getByText("required")).toBeTruthy();
});

test("an empty field sends nothing, null and empty text go through the JSON view, and typing takes over", async () => {
  const { user } = await openPanel({
    name: "s",
    annotations: { readOnlyHint: true },
    inputSchema: {
      properties: { q: { type: ["string", "null"] }, state: { enum: ["open", "closed"] } },
    },
  });
  expect(screen.queryByText("not sent")).toBeNull();
  expect(screen.queryByRole("button", { name: "Send null" })).toBeNull();
  const q = screen.getByRole("textbox", { name: /q/ });
  await user.type(q, "x");
  await user.clear(q);
  await user.selectOptions(screen.getByRole("combobox", { name: /state/ }), "closed");
  await user.selectOptions(screen.getByRole("combobox", { name: /state/ }), "choose…");
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  const json = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Arguments as JSON" });
  expect(JSON.parse(json.value)).toEqual({});
  await user.clear(json);
  await user.type(json, '{{"q": null}');
  await user.click(screen.getByRole("button", { name: "Edit as a form" }));
  expect(screen.getByText("Also sent, from the JSON view: q")).toBeTruthy();
  await user.type(screen.getByRole("textbox", { name: /q/ }), "hi");
  expect(screen.queryByText(/Also sent/)).toBeNull();
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  expect(JSON.parse(screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Arguments as JSON" }).value)).toEqual({
    q: "hi",
  });
});

test("the JSON view says when it can't be read back into the form", async () => {
  const { user } = await openPanel({ name: "s", inputSchema: { properties: { q: { type: "string" } } } });
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  const json = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Arguments as JSON" });
  await user.clear(json);
  await user.type(json, "[[");
  await user.click(screen.getByRole("button", { name: "Edit as a form" }));
  expect(screen.getByRole("alert").textContent).toBe("This isn't valid JSON.");
  expect(json.getAttribute("aria-describedby")).toBe(screen.getByRole("alert").id);
});

test("Try it fills in the values a schema supplies, and a reopened row keeps what was typed", async () => {
  const { user } = await openPanel({
    name: "create_issue",
    inputSchema: {
      properties: {
        title: { type: "string" },
        team: { type: "string", enum: ["eng", "ops"], examples: ["ops"] },
        priority: { type: "integer", minimum: 1, examples: [2] },
        due: { type: "string", format: "date" },
        project: { type: "string", default: "web" },
      },
      required: ["title", "team", "priority", "due"],
    },
  });
  expect(screen.getByRole<HTMLSelectElement>("combobox", { name: /team/ }).selectedOptions[0]?.text).toBe("ops");
  expect(screen.getByRole<HTMLInputElement>("textbox", { name: /priority/ }).value).toBe("2");
  expect(screen.getByRole<HTMLInputElement>("textbox", { name: /title/ }).value).toBe("");
  await user.type(screen.getByRole("textbox", { name: /title/ }), "Crash on save");
  await user.click(screen.getByRole("button", { name: "Fold" }));
  await user.click(screen.getByRole("button", { name: "Fold" }));
  await user.click(screen.getByText("Try it"));
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  const json = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Arguments as JSON" });
  expect(JSON.parse(json.value)).toEqual({ title: "Crash on save", team: "ops", priority: 2, due: "2026-01-01" });
});

test("the form and the JSON view list required arguments first, then optional ones, in the schema's order", async () => {
  const { user } = await openPanel({
    name: "search",
    inputSchema: {
      properties: {
        page: { type: "integer" },
        query: { type: "string" },
        sort: { type: "string" },
        org: { type: "string" },
      },
      required: ["org", "query"],
    },
  });
  const names = [...document.querySelectorAll(".arg .field-name")].map((el) => el.textContent);
  expect(names).toEqual(["query", "org", "page", "sort"]);
  for (const name of ["sort", "org", "query", "page"]) {
    await user.type(screen.getByRole("textbox", { name: new RegExp(`^${name}`) }), "1");
  }
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  const json = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Arguments as JSON" });
  expect(json.value.match(/"\w+":/g)).toEqual(['"query":', '"org":', '"page":', '"sort":']);
});

test("a required argument with only a type stays empty, hints at its type, and Run says it's required, after clearing too", async () => {
  const { api, user } = await openPanel({
    name: "get_issue",
    annotations: { readOnlyHint: true },
    inputSchema: { properties: { number: { type: "integer", minimum: 1 } }, required: ["number"] },
  });
  const field = screen.getByRole<HTMLInputElement>("textbox", { name: /number/ });
  expect(field.value).toBe("");
  expect(field.placeholder).toBe("whole number, at least 1");
  await user.type(field, "3");
  await user.clear(field);
  await user.click(screen.getByRole("button", { name: "Run get_issue" }));
  expect(screen.getByText("number is required.")).toBeTruthy();
  expect(api.paths()).not.toContain("/api/call");
});

test("a long number id goes out and shows in the result as typed, through the JSON view and back", async () => {
  const id = "9007199254740993";
  const { api, user } = await openPanel({
    name: "get_issue",
    annotations: { readOnlyHint: true },
    inputSchema: { properties: { id: { type: "integer" }, filter: { type: "object" } } },
  });
  api.queue("/api/call", ({ body }) => callResult({ structuredContent: body }));
  await user.type(screen.getByRole("textbox", { name: /^id/ }), id);
  await user.click(screen.getByRole("textbox", { name: /^filter/ }));
  await user.paste(`{"ids":[${id}]}`);
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  await user.click(screen.getByRole("button", { name: "Edit as a form" }));
  expect(screen.getByRole<HTMLInputElement>("textbox", { name: /^id/ }).value).toBe(id);
  await user.click(screen.getByRole("button", { name: "Run get_issue" }));

  expect((await screen.findByText("structured content")).nextElementSibling?.textContent).toContain(`"id": ${id}`);
  const sent = api.requests.find((r) => r.path === "/api/call")?.body;
  expect(JSON.stringify(sent)).toBe(`{"tool":"get_issue","arguments":{"id":${id},"filter":{"ids":[${id}]}}}`);
});

test("a composed schema says the form can't list its arguments; a schema without any says so", async () => {
  const { user } = await openPanel({ name: "c", inputSchema: { allOf: [{ properties: { q: { type: "string" } } }] } });
  expect(screen.getByText(/see the JSON schema, and edit as JSON/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Fold" }));
  render(<Row spec={{ name: "none", inputSchema: { properties: {} } }} />);
  await user.click(screen.getAllByText("Try it").at(-1) ?? document.body);
  expect(screen.getByText("Takes no arguments.")).toBeTruthy();
});

test("a text-or-list field sends what's typed as text, and a JSON list as the list", async () => {
  const { user } = await openPanel({
    name: "ask_wiki_question",
    annotations: { readOnlyHint: true },
    inputSchema: {
      properties: { repoName: { anyOf: [{ type: "string" }, { type: "array", items: { type: "string" } }] } },
      required: ["repoName"],
    },
  });
  const field = screen.getByRole<HTMLTextAreaElement>("textbox", { name: /repoName/ });
  expect(field.placeholder).toBe("text, or a JSON list");
  await user.type(field, "getfusi/mini");
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  const json = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Arguments as JSON" });
  expect(JSON.parse(json.value)).toEqual({ repoName: "getfusi/mini" });
  await user.clear(json);
  await user.type(json, '{{"repoName": [["a/b", "c/d"]}');
  await user.click(screen.getByRole("button", { name: "Edit as a form" }));
  expect(JSON.parse(screen.getByRole<HTMLTextAreaElement>("textbox", { name: /repoName/ }).value)).toEqual([
    "a/b",
    "c/d",
  ]);
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  expect(JSON.parse(screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Arguments as JSON" }).value)).toEqual({
    repoName: ["a/b", "c/d"],
  });
});

test("an enum offers its text values as plain words and still sends the value picked", async () => {
  const { user } = await openPanel({
    name: "set_priority",
    annotations: { readOnlyHint: true },
    inputSchema: { properties: { level: { enum: ["low", "high", 3] } } },
  });
  const level = screen.getByRole<HTMLSelectElement>("combobox", { name: /level/ });
  expect([...level.options].map((o) => o.text)).toEqual(["choose…", "low", "high", "3"]);
  await user.selectOptions(level, "high");
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  const json = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Arguments as JSON" });
  expect(JSON.parse(json.value)).toEqual({ level: "high" });
});

test("a field whose schema is a local $ref to text is a plain text field with the definition's description", async () => {
  const { user } = await openPanel({
    name: "read_wiki",
    annotations: { readOnlyHint: true },
    inputSchema: {
      properties: { repo: { $ref: "#/$defs/Repo" }, owner: { $ref: "#/$defs/Owner" } },
      $defs: {
        Repo: { type: "string", description: "A GitHub repository, like owner/name." },
        Owner: { type: "object", properties: { login: { type: "string" } } },
      },
    },
  });
  const repo = screen.getByRole("textbox", { name: /repo/ });
  expect(repo.tagName).toBe("INPUT");
  expect(document.querySelector(`label[for="${repo.id}"] .field-type`)?.textContent).toBe("string");
  expect(screen.getByText("A GitHub repository, like owner/name.")).toBeTruthy();
  expect(screen.getByText("Owner", { selector: ".field-type" })).toBeTruthy();
  await user.type(repo, "getfusi/mini");
  await user.click(screen.getByRole("button", { name: "Edit as JSON" }));
  const json = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Arguments as JSON" });
  expect(JSON.parse(json.value)).toEqual({ repo: "getfusi/mini" });
});
