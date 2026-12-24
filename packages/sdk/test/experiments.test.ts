import { expect, test } from "bun:test";
import { version, versions } from "../src/experiments";

test("the box's version, and today's without one", () => {
  const request = new Request("https://shop.example.com/", { headers: { "x-tiffin-experiments": "price=b, headline=a" } });
  expect(versions(request)).toEqual({ price: "b", headline: "a" });
  expect(version(request, "price")).toBe("b");
  expect(version(request.headers, "price")).toBe("b");
  expect(version(request, "other")).toBe("a");
  expect(version(new Headers(), "price")).toBe("a");
});

test("in development the address says which one to show", () => {
  expect(version(new Request("http://localhost:3000/?tiffin-version=price:b,headline:c"), "headline")).toBe("c");
  expect(version(new Request("http://localhost:3000/?tiffin-version=price"), "price")).toBe("a");
  // On a box the box decides, whatever the address says.
  expect(version(new Request("https://x.test/?tiffin-version=price:b", { headers: { "x-tiffin-experiments": "price=a" } }), "price")).toBe("a");
});
