import { screen, waitFor } from "@testing-library/preact";
import { expect, test, vi } from "vitest";
import { apiError, readyServer } from "./testing/fake_api.ts";
import { pollNow, renderApp, renderAppWith } from "./testing/page.tsx";

const linear = () => readyServer("linear", [{ name: "a" }]);

test("the page trades its link's one-time entry for a session, drops it from the address, and greets a sign-in", async () => {
  history.replaceState(null, "", "/#t=entry-1&s=linear&login=1");
  const { api } = renderAppWith((fake) => fake.queue("/api/session", { bearer: "b-1", server: "linear" }), linear());
  expect(await screen.findByText("linear is now connected to mini.")).toBeTruthy();
  expect(location.hash).toBe("");
  expect(api.requests[0]).toMatchObject({ path: "/api/session", body: { entry: "entry-1" } });
  expect(api.requests.slice(1).map((r) => r.authorization)).toEqual(api.requests.slice(1).map(() => "Bearer b-1"));
});

test("an entry that's spent or expired ends the page with how to open it again", async () => {
  history.replaceState(null, "", "/#t=spent&s=linear");
  renderAppWith((fake) => fake.queue("/api/session", apiError(403, "forbidden")), linear());
  expect((await screen.findByRole("alert")).textContent).toBe(
    "This page's session has ended. To open this page again, run:mini config linear",
  );
});

test("refreshes that keep failing say so above the page, which stays, and the notice goes once one works", async () => {
  const { api } = renderApp(linear());
  await screen.findByRole("heading", { name: "linear" });
  const offline = new TypeError("Failed to fetch");
  api.queue("/api/server", offline, offline, offline);
  await pollNow(api);
  await pollNow(api);
  expect(screen.queryByRole("alert")).toBeNull();
  await pollNow(api);
  expect(screen.getByRole("alert").textContent).toMatch(
    /^This page can't reach mini, so what it shows may be out of date/,
  );
  expect(screen.getByRole("heading", { name: "linear" })).toBeTruthy();
  await pollNow(api);
  expect(screen.queryByRole("alert")).toBeNull();
});

test("a session that ends while the page is open replaces it with how to open it again", async () => {
  const { api } = renderApp(linear());
  await screen.findByRole("heading", { name: "linear" });
  sessionStorage.setItem("mini-server", "linear");
  api.queue("/api/server", apiError(401, "session_expired"));
  await pollNow(api);
  expect(screen.getByRole("alert").textContent).toBe(
    "This page's session has ended. To open this page again, run:mini config linear",
  );
  expect(screen.queryByRole("heading", { name: "linear" })).toBeNull();
});

test("using the page keeps its session alive, touching mini at most once a minute", async () => {
  const now = vi.spyOn(Date, "now").mockReturnValue(1_000_000);
  const { api, user } = renderApp(linear());
  await screen.findByRole("heading", { name: "linear" });
  const touches = (): number => api.paths().filter((p) => p === "/api/touch").length;
  await user.click(document.body);
  await user.keyboard("x");
  await waitFor(() => expect(touches()).toBe(1));
  now.mockReturnValue(1_000_000 + 59_000);
  await user.click(document.body);
  now.mockReturnValue(1_000_000 + 61_000);
  await user.keyboard("x");
  await waitFor(() => expect(touches()).toBe(2));
});
