import { describe, expect, test } from "vitest";
import { wrap } from "./scrubMarker";
import { newSalt, pseudonymize, scrubEvent, scrubId, type ScrubbableEvent } from "./telemetryScrub";

const SALT = "00112233445566778899aabbccddeeff";
const DIR_ID = `dir:${wrap("subdir/风景")}`;
const NEXT_DIR_ID = `dir:${wrap("subdir/下一项")}`;
const IMAGE_ID = `img:1700000000000000000:${wrap("subdir/风景/a.png")}`;
const NOTE_ID = `note:${wrap("subdir/笔记")}`;
const SESSION_ID = "550e8400-e29b-41d4-a716-446655440000";

function sampleEvent(): ScrubbableEvent {
  return {
    message: `post-commit-navigation:error-classified ${DIR_ID}`,
    request: { url: `http://localhost:34898/session/abc?dir=${DIR_ID}` },
    exception: {
      values: [
        {
          type: "Error",
          value: `无法打开 ${IMAGE_ID}`,
          stacktrace: {
            frames: [
              {
                filename: "/src/composables/useSessionNextDirectory.ts",
                abs_path: "src/composables/useSessionNextDirectory.ts",
                function: "captureNavigationEvent",
                module: "useSessionNextDirectory",
                context_line: `const id = "${DIR_ID}";`,
                pre_context: ["const step = 'error-classified';"],
                post_context: ["return;"],
                lineno: 42,
              },
            ],
          },
        },
      ],
    },
    extra: {
      step: "error-classified",
      sessionId: SESSION_ID,
      directoryId: DIR_ID,
      directoryRelPath: wrap("subdir/风景"),
      parentId: `dir:${wrap("parent/私密目录")}`,
      nextDirectoryId: NEXT_DIR_ID,
      imageId: IMAGE_ID,
      noteId: NOTE_ID,
      arbitraryServerField: `前缀 ${wrap("new/server/defined/path")} 后缀`,
      cursor: { after: "e5b09f", sortKey: "page\x00dir", query: "风景" },
      stats: [{ id: DIR_ID, isCompleted: false }],
      statsSnapshot: { totalCount: 2, isCompleted: false },
      decisionBranch: "paged",
      errorClass: "local",
      message: `打开 ${IMAGE_ID} 失败`,
    },
    tags: { release: "v1.2.3", trace: "deadbeef" },
    contexts: { runtime: { sdk: "sentry.javascript.vue", version: "9.0.0" } },
    breadcrumbs: [
      {
        message: "post-commit-navigation:decision-resolved",
        data: { directoryId: DIR_ID, nextDirectoryId: NEXT_DIR_ID, sessionId: SESSION_ID },
      },
      {
        message: `GET /image/sig/${IMAGE_ID}?width=200`,
        data: { url: `http://localhost:34898/image/sig/${IMAGE_ID}` },
      },
    ],
  };
}

describe("发送前脱敏", () => {
  test("只替换标记区间，盐随事件下发且同一事件伪标识一致", () => {
    const result = scrubEvent(sampleEvent(), SALT);

    expect(result.extra?.scrubSalt).toBe(SALT);
    expect(result.extra?.directoryId).toBe(`dir:!${pseudonymize("subdir/风景", SALT)}`);
    expect(result.extra?.imageId).toBe(
      `img:1700000000000000000:!${pseudonymize("subdir/风景/a.png", SALT)}`,
    );
    expect(result.extra?.noteId).toBe(`note:!${pseudonymize("subdir/笔记", SALT)}`);
    expect(result.extra?.directoryId).toBe(result.breadcrumbs?.[0]?.data?.directoryId);
    expect(result.extra?.nextDirectoryId).toBe(`dir:!${pseudonymize("subdir/下一项", SALT)}`);
    expect(result.extra?.directoryRelPath).toBe(`!${pseudonymize("subdir/风景", SALT)}`);
  });

  test("用户数据片段不进入序列化事件，包括正文与 URL 中的标记", () => {
    const serialized = JSON.stringify(scrubEvent(sampleEvent(), SALT));

    for (const secret of [
      "subdir/风景",
      "subdir/下一项",
      "parent/私密目录",
      "subdir/笔记",
      "new/server/defined/path",
      "e5b09f",
      "page\x00dir",
    ]) {
      expect(serialized).not.toContain(secret);
    }
  });

  test("应用自身数据逐字保留：栈帧、行号、数值、SDK、状态码与路由结构", () => {
    const result = scrubEvent(sampleEvent(), SALT);
    const frame = result.exception?.values?.[0]?.stacktrace?.frames?.[0];

    expect(frame?.filename).toBe("/src/composables/useSessionNextDirectory.ts");
    expect(frame?.function).toBe("captureNavigationEvent");
    expect(frame?.lineno).toBe(42);
    expect(frame?.pre_context).toEqual(["const step = 'error-classified';"]);
    expect(frame?.post_context).toEqual(["return;"]);
    expect(frame?.context_line).toBe(`const id = "dir:!${pseudonymize("subdir/风景", SALT)}";`);
    expect(result.exception?.values?.[0]?.type).toBe("Error");
    expect(result.message).toContain("post-commit-navigation:error-classified");
    expect(result.request?.url).toContain("/session/abc?dir=");
    expect(result.extra?.statsSnapshot).toEqual({ totalCount: 2, isCompleted: false });
    expect(result.extra?.decisionBranch).toBe("paged");
    expect(result.extra?.errorClass).toBe("local");
    expect(result.tags).toEqual({ release: "v1.2.3", trace: "deadbeef" });
    expect(result.contexts).toEqual({
      runtime: { sdk: "sentry.javascript.vue", version: "9.0.0" },
    });
    expect(result.breadcrumbs?.[0]?.message).toBe("post-commit-navigation:decision-resolved");
    expect(result.breadcrumbs?.[1]?.message).toContain("GET /image/sig/");
  });

  test("已知敏感字段仍按业务规则脱敏，会话 UUID 不脱敏", () => {
    const result = scrubEvent(sampleEvent(), SALT);
    const cursor = result.extra?.cursor as Record<string, string>;

    expect(cursor.after).toBe(scrubId("e5b09f", SALT, "cursor:"));
    expect(cursor.sortKey).toBe(scrubId("page\x00dir", SALT, "cursor:"));
    expect(cursor.query).toBe(scrubId("风景", SALT, "cursor:"));
    expect(result.extra?.sessionId).toBe(SESSION_ID);
    expect(result.breadcrumbs?.[0]?.data?.sessionId).toBe(SESSION_ID);
  });

  test("新增服务端定义字段直接按格式包装即被脱敏，脱敏器零改动", () => {
    const result = scrubEvent(sampleEvent(), SALT);
    expect(result.extra?.arbitraryServerField).toBe(
      `前缀 !${pseudonymize("new/server/defined/path", SALT)} 后缀`,
    );
  });

  test("不同盐得到不同伪标识，哈希可复算", () => {
    const first = scrubEvent(sampleEvent(), SALT);
    const second = scrubEvent(sampleEvent(), "ffeeddccbbaa99887766554433221100");

    expect(first.extra?.directoryId).not.toBe(second.extra?.directoryId);
    expect(first.extra?.directoryId).toBe(`dir:!${pseudonymize("subdir/风景", SALT)}`);
    expect(pseudonymize("subdir/风景", SALT)).toHaveLength(16);
  });

  test("每次事件生成不同的随机盐", () => {
    expect(newSalt()).toMatch(/^[0-9a-f]{32}$/);
    expect(newSalt()).not.toBe(newSalt());
  });
});
