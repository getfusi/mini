import { screen, waitFor } from "@testing-library/preact";
import { expect, test } from "vitest";
import type { Permission, Permissions } from "../api/types.ts";
import { apiError, readyServer, type Body } from "../testing/fake_api.ts";
import { openUnfoldedList, pollNow, toolSwitch } from "../testing/page.tsx";

const saved = (tools: Permissions["tools"], new_tools: Permission = "enabled"): Permissions => ({ new_tools, tools });

const linear = () =>
  readyServer(
    "linear",
    [{ name: "list_issues" }, { name: "save_issue", permission: "disabled" }, { name: "get_team" }],
    {
      permissions: saved({ save_issue: "disabled", old_tool: "disabled" }),
    },
  );

function applyButton(): HTMLElement {
  return screen.getByRole("button", { name: "Apply changes to linear" });
}

test("Apply sends the staged changes and the permissions the page loaded, then says it's saved and hands focus to that", async () => {
  const { api, user } = await openUnfoldedList(linear());
  await user.click(toolSwitch("list_issues"));
  await user.click(toolSwitch("save_issue"));
  expect(screen.getByRole("status", { name: "" }).textContent).toBe("Disable 1 tool, enable 1 tool");
  await user.click(applyButton());
  await screen.findByText("Saved. Agents see the change now.");
  const apply = api.requests.find((r) => r.path === "/api/apply");
  expect(apply?.body).toEqual({
    tools: { list_issues: "disabled", save_issue: "enabled" },
    remove: [],
    loaded: linear().permissions,
  });
  await waitFor(() => expect(document.activeElement?.textContent).toBe("Saved. Agents see the change now."));
  expect(toolSwitch("list_issues").getAttribute("aria-checked")).toBe("false");
  expect(screen.queryByRole("button", { name: "Discard" })).toBeNull();
});

test("while Apply is in flight both buttons stay focusable but inert, and the status says so", async () => {
  const { api, user } = await openUnfoldedList(linear());
  let answer: (value: Body) => void = () => {};
  api.queue("/api/apply", () => new Promise((resolve) => (answer = resolve)));
  await user.click(toolSwitch("get_team"));
  await user.click(applyButton());
  expect(screen.getByText("Applying…")).toBeTruthy();
  for (const button of [applyButton(), screen.getByRole("button", { name: "Discard" })]) {
    expect(button.getAttribute("aria-disabled")).toBe("true");
  }
  await user.click(screen.getByRole("button", { name: "Discard" }));
  await user.click(toolSwitch("list_issues"));
  expect(toolSwitch("list_issues").getAttribute("aria-checked")).toBe("true");
  answer({ ...linear(), permissions: saved({ save_issue: "disabled", old_tool: "disabled", get_team: "disabled" }) });
  await screen.findByText("Saved. Agents see the change now.");
  expect(api.paths().filter((p) => p === "/api/apply")).toHaveLength(1);
});

test("a failed Apply keeps the changes and shows why", async () => {
  const { api, user } = await openUnfoldedList(linear());
  api.queue("/api/apply", apiError(409, "conflict", "mini won't rewrite linear.yaml"));
  await user.click(toolSwitch("get_team"));
  await user.click(applyButton());
  await screen.findByRole("alert");
  await pollNow(api);
  expect(screen.getByRole("alert").textContent).toBe("mini won't rewrite linear.yaml");
  expect(toolSwitch("get_team").getAttribute("aria-checked")).toBe("false");
  expect(applyButton()).toBeTruthy();
});

test("an Apply refused because the file changed shows the outside-change notice and keeps the staged changes", async () => {
  const { api, user } = await openUnfoldedList(linear());
  await user.click(toolSwitch("get_team"));
  api.queue("/api/apply", apiError(409, "changed_since_load", "linear's tool settings changed outside this page."));
  api.view = { ...linear(), permissions: saved({ old_tool: "disabled", list_issues: "disabled" }) };
  await user.click(applyButton());
  expect((await screen.findByRole("alert")).textContent).toMatch(/These settings changed outside this page/);
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(toolSwitch("get_team").getAttribute("aria-checked")).toBe("false");
  expect(applyButton()).toHaveProperty("disabled", true);
});

test("Apply after Review sends what the page now shows as loaded, also when the file went back", async () => {
  const { api, user } = await openUnfoldedList(linear());
  await user.click(toolSwitch("get_team"));
  api.view = { ...linear(), permissions: saved({ old_tool: "disabled", save_issue: "disabled" }, "disabled") };
  await pollNow(api);
  await user.click(await screen.findByRole("button", { name: "Review" }));
  expect(screen.getByText("New tools now stay disabled until you enable them.")).toBeTruthy();
  api.view = linear();
  await pollNow(api);
  await user.click(applyButton());
  await screen.findByText("Saved. Agents see the change now.");
  expect(api.requests.find((r) => r.path === "/api/apply")?.body).toMatchObject({
    loaded: linear().permissions,
  });
});

test("Apply waits while the saved settings changed outside the page, until the user reviews what changed", async () => {
  const { api, user } = await openUnfoldedList(linear());
  await user.click(toolSwitch("list_issues"));
  api.view = { ...linear(), permissions: saved({ old_tool: "disabled", get_team: "disabled" }) };
  await pollNow(api);
  await screen.findByText(/These settings changed outside this page/);
  expect(applyButton()).toHaveProperty("disabled", true);
  await user.click(screen.getByRole("button", { name: "Review" }));
  expect(screen.getByText("Now disabled:").textContent).toBe("Now disabled: get_team");
  expect(screen.getByText("Now enabled:").textContent).toBe("Now enabled: save_issue");
  expect(applyButton()).toHaveProperty("disabled", false);
});

test("a save refused for a mistake in the file says so until it's fixed, and keeps the staged change", async () => {
  const { api, user } = await openUnfoldedList(linear());
  await user.click(toolSwitch("get_team"));
  api.view = { ...linear(), config_problem: { detail: "bad tool_timeout", uses_previous: true } };
  api.queue("/api/apply", apiError(422, "file_has_mistake", "Fix linear.yaml first; nothing was saved."));
  await user.click(applyButton());
  expect((await screen.findByRole("alert")).textContent).toBe("Fix linear.yaml first; nothing was saved.");
  await pollNow(api);
  expect(screen.getByRole("alert")).toBeTruthy();

  api.view = linear();
  await pollNow(api);

  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  expect(toolSwitch("get_team").getAttribute("aria-checked")).toBe("false");
  await user.click(applyButton());
  await screen.findByText("Saved. Agents see the change now.");
});

test("Discard drops every staged change", async () => {
  const { user } = await openUnfoldedList(linear());
  await user.click(toolSwitch("get_team"));
  await user.click(screen.getByRole("switch", { name: /Automatically enable new tools/ }));
  await user.click(screen.getByRole("button", { name: "Discard" }));
  expect(toolSwitch("get_team").getAttribute("aria-checked")).toBe("true");
  expect(screen.queryByRole("region", { name: "Changes to tools" })).toBeNull();
});

test("turning automatic enabling off stages it, and Apply sends the switch", async () => {
  const { api, user } = await openUnfoldedList(linear());
  await user.click(screen.getByRole("switch", { name: /Automatically enable new tools/ }));
  expect(screen.getByText("will be disabled")).toBeTruthy();
  await user.click(applyButton());
  await screen.findByText("Saved. Agents see the change now.");
  expect(api.requests.find((r) => r.path === "/api/apply")?.body).toEqual({
    new_tools: "disabled",
    tools: {},
    remove: [],
    loaded: linear().permissions,
  });
});

test("removing names the server no longer offers stages it, can be undone, and Apply sends their names", async () => {
  const { api, user } = await openUnfoldedList(linear());
  await user.click(screen.getByRole("button", { name: "Remove from configuration" }));
  expect(screen.getByText("will be removed")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Keep it in your configuration" }));
  expect(screen.queryByText("will be removed")).toBeNull();
  await user.click(screen.getByRole("button", { name: "Remove from configuration" }));
  await user.click(applyButton());
  await screen.findByText("Saved. Agents see the change now.");
  expect(api.requests.find((r) => r.path === "/api/apply")?.body).toEqual({
    tools: {},
    remove: ["old_tool"],
    loaded: linear().permissions,
  });
});

test("a staged change to a tool the server stops offering is dropped, and the page says so", async () => {
  const { api, user } = await openUnfoldedList(linear());
  await user.click(toolSwitch("get_team"));
  api.view = { ...linear(), tools: linear().tools.filter((t) => t.name !== "get_team") };
  await pollNow(api);
  await screen.findByText("get_team is no longer offered, so its change was dropped.");
  expect(screen.queryByRole("region", { name: "Changes to tools" })).toBeNull();
});

test("the page asks before it closes while changes are staged", async () => {
  const { user } = await openUnfoldedList(linear());
  const unload = (): boolean => {
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  };
  expect(unload()).toBe(false);
  await user.click(toolSwitch("get_team"));
  expect(unload()).toBe(true);
  await user.click(screen.getByRole("button", { name: "Discard" }));
  await waitFor(() => expect(unload()).toBe(false));
});
