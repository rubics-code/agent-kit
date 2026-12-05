import { describe, expect, it } from "vitest";
import { area, rightsText } from "./people";

describe("people", () => {
  it("names the area of a tool", () => {
    expect(area({ name: "shopify_add_stock", group: "shopify", roles: {} })).toBe("shopify");
    expect(area({ name: "ops_put_beer", roles: {} })).toBe("ops");
    expect(area({ name: "kit_put_user", roles: {} })).toBe("users");
  });
  it("says what a role may do", () => {
    expect(rightsText(undefined, [])).toBe("No");
    expect(rightsText({ use: true, approve: true }, [])).toBe("Use · approve");
    expect(rightsText({ use: true, approve: false }, ["an owner"])).toBe("Use · an owner approves");
  });
});
