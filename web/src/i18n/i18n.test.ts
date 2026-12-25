import { describe, expect, it } from "vitest";
import en from "./locales/en.json";
import ka from "./locales/ka.json";
import ru from "./locales/ru.json";
import { pickLang } from ".";

type Tree = { [k: string]: string | Tree };

function flatten(t: Tree, prefix = ""): Map<string, string> {
  const out = new Map<string, string>();
  for (const [k, v] of Object.entries(t)) {
    const key = prefix ? `${prefix}.${k}` : k;
    if (typeof v === "string") out.set(key, v);
    else for (const [kk, vv] of flatten(v, key)) out.set(kk, vv);
  }
  return out;
}

const vars = (s: string) => [...s.matchAll(/\{\{(\w+)\}\}/g)].map((m) => m[1]).sort();

describe("catalogs", () => {
  const base = flatten(en);
  for (const [name, cat] of Object.entries({ ru, ka })) {
    it(`${name} has every English key with the same placeholders`, () => {
      const other = flatten(cat);
      expect([...other.keys()].sort()).toEqual([...base.keys()].sort());
      for (const [k, v] of base) expect(vars(other.get(k) ?? ""), k).toEqual(vars(v));
    });
  }

  it("picks the first supported language", () => {
    expect(pickLang(undefined, "ru-RU")).toBe("ru");
    expect(pickLang("ka", "ru")).toBe("ka");
    expect(pickLang("de", "fr")).toBe("en");
  });
});
