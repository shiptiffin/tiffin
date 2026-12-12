import { expect, test } from "bun:test";
import { collector, navigation, visitPath } from "./visit";

test("only report route changes after the edge's document hit", () => {
  expect(navigation(null, "/")).toBeNull();
  expect(navigation("/", "/")).toBeNull();
  expect(navigation("/", "/start")).toBe("/start");
  expect(navigation("/start", "/")).toBe("/");
  expect(visitPath("/start?token=private#code")).toBe("/start");
  expect(visitPath("/account/box-123")).toBeNull();
  expect(visitPath("/docs/agent-onboarding")).toBe("/docs/agent-onboarding");
});
test("only the public collector is made available to the browser", () => {
  expect(collector("https://t.box.example/script.js")).toBe("https://t.box.example/e");
  for (const bad of [undefined, "", "https://secret@t.example/script.js", "http://localhost/track", "invalid"]) expect(collector(bad)).toBeNull();
});
