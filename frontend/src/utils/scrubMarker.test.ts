import { describe, expect, test } from "vitest";
import { scan, unwrap, unwrapIdPayload, wrap } from "./scrubMarker";

function digitsOf(value: number): string {
  return String(value).padStart(3, "0");
}

function closingOf(marked: string): string {
  return marked.slice(1, 4).split("").toReversed().join("");
}

function baseDigits(data: string): number {
  const bytes = new TextEncoder().encode(data);
  let hash = 2166136261 >>> 0;
  for (const byte of bytes) hash = Math.imul(hash ^ byte, 16777619) >>> 0;
  return hash % 1000;
}

describe("需脱敏标记", () => {
  test("包装格式可逆且数字幂等", () => {
    const data = "subdir/风景/a.png";
    const marked = wrap(data);

    expect(marked).toMatch(/^!\d{3}/);
    expect(marked).toMatch(/\d{3}$/);
    expect(marked.endsWith(closingOf(marked))).toBe(true);
    expect(wrap(data)).toBe(marked);
    expect(wrap("other/file.png")).not.toBe(marked);
  });

  test("解包保留原样的标点、反斜杠、中文与感叹号", () => {
    for (const data of ["a-b\\c.png", "subdir/风景", ".", "含!123数字的路径", "dir:not-a-marker"]) {
      expect(unwrap(wrap(data))).toBe(data);
    }
  });

  test("普通文本不被误判为标记", () => {
    for (const value of ["subdir/风景/a.png", "!12abc21", "!123abc", "!123abc999", "!abc321"]) {
      expect(unwrap(value)).toBeUndefined();
    }
  });

  test("扫描只替换标记区间", () => {
    const input = `前缀 ${wrap("subdir/风景/a.png")} 后缀 ${wrap("note")} 结束`;
    expect(scan(input, (data) => `[${data}]`)).toBe("前缀 [subdir/风景/a.png] 后缀 [note] 结束");
  });

  test("无标记文本逐字保留", () => {
    const input = "C:\\Users\\alice\\photo.jpg 与 !123 未闭合 都不是标记";
    expect(scan(input, () => "[redacted]")).toBe(input);
  });

  test("数据中的普通字符与反斜杠不构成精确闭合信号", () => {
    const data = "a-b\\c-!456d";
    const marked = wrap(data);
    expect(scan(marked, () => "[redacted]")).toMatch(/^\[redacted\]/);
    expect(unwrap(marked)).toBe(data);
  });

  test("冲突时直接使用派生标记，扫描在首次闭合处结束", () => {
    let conflictData = "";
    for (let i = 0; i < 20000 && !conflictData; i += 1) {
      const candidate = `f${String(i).padStart(5, "0")}`;
      const closing = digitsOf(baseDigits(candidate)).split("").toReversed().join("");
      if (candidate.includes(closing)) conflictData = candidate;
    }
    expect(conflictData).not.toBe("");

    const marked = wrap(conflictData);
    expect(marked).toBe(`!${marked.slice(1, 4)}${conflictData}${closingOf(marked)}`);

    const result = scan(`前${marked}`, (data) => `[${data}]`);
    expect(result.startsWith("前[")).toBe(true);
    expect(result).not.toBe(`前${marked}`);

    expect(unwrap(marked)).toBe(conflictData);
  });

  test("剥离 ID 前缀后能解出标记数据，未标记 ID 原样返回", () => {
    expect(unwrapIdPayload(`dir:${wrap("subdir/风景")}`, "dir:")).toBe("subdir/风景");
    expect(unwrapIdPayload("dir:legacy/path", "dir:")).toBe("legacy/path");
  });
});
