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
      cursor: {
        cursor: "opaque-cursor",
        filter: '{"query":"风景"}',
        orderBy: "PROGRESSIVE_LATEST_IMAGE_TIME ASC",
      },
      statsSnapshot: { totalCount: 2, isCompleted: false },
      decisionBranch: "resolved",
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
      "opaque-cursor",
      "PROGRESSIVE_LATEST_IMAGE_TIME ASC",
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
    expect(result.extra?.decisionBranch).toBe("resolved");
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

    expect(cursor.cursor).toBe(scrubId("opaque-cursor", SALT, "cursor:"));
    expect(cursor.filter).toBe(scrubId('{"query":"风景"}', SALT, "cursor:"));
    expect(cursor.orderBy).toBe(
      scrubId("PROGRESSIVE_LATEST_IMAGE_TIME ASC", SALT, "cursor:"),
    );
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

  test("图片请求面包屑只遮盖相对路径，保留路由与查询串", () => {
    const sig = "YmFzZTY0dXJsLXNhZmUtc2lnbmF0dXJlLXZhbHVl";
    const relPath = "subdir/%E9%A3%8E%E6%99%AF/a%20b.png";
    const query = "t=1700000000&s=12345&w=256&raw";
    const url = `/image/${sig}/${relPath}?${query}`;
    const expected = `/image/${sig}/!${pseudonymize(relPath, SALT)}?${query}`;

    const result = scrubEvent(
      {
        breadcrumbs: [
          { message: `GET ${url}`, data: { url: `http://<host>${url}` } },
          { message: `HEAD ${url}`, data: { url: `http://<host>${url}` } },
        ],
      },
      SALT,
    );

    expect(result.breadcrumbs?.[0]?.message).toBe(`GET ${expected}`);
    expect(result.breadcrumbs?.[0]?.data?.url).toBe(`http://<host>${expected}`);
    expect(result.breadcrumbs?.[1]?.message).toBe(`HEAD ${expected}`);
    expect(result.breadcrumbs?.[1]?.data?.url).toBe(`http://<host>${expected}`);
  });

  test("图片 URL 在任意字符串位置按同一规则遮盖", () => {
    const sig = "c2lnbmF0dXJlLXZhbHVl";
    const relPath = "%E7%A7%81%E5%AF%86%E7%9B%AE%E5%BD%95/%E7%85%A7%E7%89%87.png";
    const url = `/image/${sig}/${relPath}?w=256&raw`;
    const expected = `/image/${sig}/!${pseudonymize(relPath, SALT)}?w=256&raw`;

    const result = scrubEvent(
      {
        message: `加载失败 ${url}`,
        request: { url: `https://<host>${url}` },
        exception: {
          values: [
            {
              type: "Error",
              value: `fetch ${url} failed`,
              stacktrace: {
                frames: [
                  {
                    filename: url,
                    function: "loadImage",
                    context_line: `src = "${url}";`,
                    pre_context: [url],
                    post_context: [`retry(${url})`],
                    lineno: 42,
                  },
                ],
              },
            },
          ],
        },
        extra: { nested: { url }, list: [url, { url }] },
        tags: { url },
        contexts: { page: { url } },
      },
      SALT,
    );

    const frame = result.exception?.values?.[0]?.stacktrace?.frames?.[0];

    expect(result.message).toBe(`加载失败 ${expected}`);
    expect(result.request?.url).toBe(`https://<host>${expected}`);
    expect(result.exception?.values?.[0]?.value).toBe(`fetch ${expected} failed`);
    expect(frame?.filename).toBe(expected);
    expect(frame?.function).toBe("loadImage");
    expect(frame?.context_line).toBe(`src = "${expected}";`);
    expect(frame?.pre_context).toEqual([expected]);
    expect(frame?.post_context).toEqual([`retry(${expected})`]);
    expect(frame?.lineno).toBe(42);
    expect(result.extra?.nested).toEqual({ url: expected });
    expect(result.extra?.list).toEqual([expected, { url: expected }]);
    expect(result.tags).toEqual({ url: expected });
    expect(result.contexts).toEqual({ page: { url: expected } });
  });

  test("非图片 URL 逐字保留，标记区间与图片规则共存", () => {
    const sig = "c2lnbmF0dXJl";
    const relPath = "%E9%A3%8E%E6%99%AF/a.png";
    const secret = "私密/目录";
    const plain = [
      "/session/abc?dir=dir%3Aabc",
      `/image/${sig}/no-query`,
      `/image//a.png?w=1`,
      `/image/${sig}/?w=1`,
      `/image/${sig}?x=1/a.png`,
    ];
    const imageURL = `/image/${sig}/${relPath}?w=256`;

    const result = scrubEvent(
      {
        message: `${wrap(secret)} ${imageURL} ${plain.join(" ")}`,
        extra: { relPath: wrap(secret), urls: plain },
      },
      SALT,
    );

    expect(result.message).toBe(
      `!${pseudonymize(secret, SALT)} /image/${sig}/!${pseudonymize(relPath, SALT)}?w=256 ${plain.join(" ")}`,
    );
    expect(result.extra?.relPath).toBe(`!${pseudonymize(secret, SALT)}`);
    expect(result.extra?.urls).toEqual(plain);
  });

  test("同一事件相同相对路径得到相同伪标识，不同盐得到不同伪标识", () => {
    const sig = "c2lnbmF0dXJl";
    const relPath = "private/a%20b.png";
    const first = `/image/${sig}/${relPath}?w=256`;
    const second = `/image/${sig}/${relPath}?w=512`;
    const third = `/image/${sig}/private/c.png?w=256`;

    const once = scrubEvent(
      { message: `${first} ${second} ${third}`, extra: { first, second } },
      SALT,
    );
    const twice = scrubEvent({ message: `${first} ${second}` }, "ffeeddccbbaa99887766554433221100");
    const hash = pseudonymize(relPath, SALT);

    expect(once.message).toBe(
      `/image/${sig}/!${hash}?w=256 /image/${sig}/!${hash}?w=512 ` +
        `/image/${sig}/!${pseudonymize("private/c.png", SALT)}?w=256`,
    );
    expect(once.extra?.first).toBe(`/image/${sig}/!${hash}?w=256`);
    expect(once.extra?.second).toBe(`/image/${sig}/!${hash}?w=512`);
    expect(twice.message).not.toBe(`/image/${sig}/!${hash}?w=256 /image/${sig}/!${hash}?w=512`);
  });

  test("已遮盖的相对路径不会被标记扫描器二次改写", () => {
    const sig = "c2lnbmF0dXJl";
    // 找一个伪标识以三位数字开头的路径，使插入的 !<hash> 形状上恰好像标记起点
    let relPath: string | undefined;
    let hash = "";
    for (let i = 0; i < 1000; i += 1) {
      const candidate = `probe-${i}.png`;
      const candidateHash = pseudonymize(candidate, SALT);
      if (/^\d{3}/.test(candidateHash)) {
        relPath = candidate;
        hash = candidateHash;
        break;
      }
    }
    expect(relPath).toBeDefined();
    const closing = hash.slice(0, 3).split("").toReversed().join("");
    const url = `/image/${sig}/${relPath}?w=1`;

    const result = scrubEvent({ message: `${url} 后缀 ${closing}` }, SALT);

    expect(result.message).toBe(`/image/${sig}/!${hash}?w=1 后缀 ${closing}`);
  });
});
