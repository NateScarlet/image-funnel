import { beforeEach, describe, expect, test, vi } from "vitest";

const sentry = vi.hoisted(() => ({
  init: vi.fn(),
  captureMessage: vi.fn(),
  addBreadcrumb: vi.fn(),
  vueIntegration: vi.fn(() => ({ name: "Vue" })),
}));

vi.mock("@sentry/vue", () => sentry);

import { unwrap, wrap } from "./scrubMarker";
import { pseudonymize, scrubEvent } from "./telemetryScrub";
import {
  captureMarkPerformance,
  captureNavigationEvent,
  captureViewerEvent,
  initTelemetry,
  sessionNavigationContext,
} from "./telemetry";

test("会话级上下文在源头包装服务端定义的相对路径", () => {
  const context = sessionNavigationContext({
    id: "session-1",
    directory: { id: "dir:parent", relPath: "subdir/风景" },
    stats: undefined,
  } as never);

  expect(context.directoryRelPath).not.toBe("subdir/风景");
  expect(unwrap(context.directoryRelPath ?? "")).toBe("subdir/风景");
  expect(context.sessionId).toBe("session-1");
});

describe("导航链路单事件上报", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  test("中间步骤写入面包屑，不发事件", () => {
    captureNavigationEvent({ step: "decision-started", directoryId: "dir:a" });

    expect(sentry.addBreadcrumb).toHaveBeenCalledTimes(1);
    expect(sentry.addBreadcrumb.mock.calls[0]?.[0]).toMatchObject({
      category: "post-commit-navigation",
      data: expect.objectContaining({ step: "decision-started", directoryId: "dir:a" }),
    });
    expect(sentry.captureMessage).not.toHaveBeenCalled();
  });

  test("终止步骤只发一个事件，携带完整步骤信息", () => {
    captureNavigationEvent({ step: "error-classified", errorClass: "local" });

    expect(sentry.captureMessage).toHaveBeenCalledTimes(1);
    expect(sentry.captureMessage.mock.calls[0]?.[1]).toMatchObject({
      fingerprint: ["post-commit-navigation", "error-classified", "local"],
      level: "error",
      extra: expect.objectContaining({ step: "error-classified", errorClass: "local" }),
    });
  });

  test("成功导航只写面包屑，不产生事件", () => {
    captureNavigationEvent({ step: "navigated-to-session", nextDirectoryId: "dir:a" });

    expect(sentry.addBreadcrumb).toHaveBeenCalledTimes(1);
    expect(sentry.captureMessage).not.toHaveBeenCalled();
  });

  test("未切换视图与视图闪烁各自产生一个事件", () => {
    captureNavigationEvent({ step: "navigation-not-switched", errorClass: "local" });
    captureNavigationEvent({ step: "navigation-flicker", errorClass: "local" });

    expect(sentry.captureMessage).toHaveBeenCalledTimes(2);
    expect(sentry.captureMessage.mock.calls.map((call) => call[1]?.fingerprint[1])).toEqual([
      "navigation-not-switched",
      "navigation-flicker",
    ]);
  });

  const markPerformance = {
    sessionId: "session-1",
    round: 0,
    imageId: "img:1:a.png",
    loadMs: 500,
    preloadMs: 80,
    decisionMs: 1200,
    markRequestMs: 40,
    markIntervalMs: 2000,
    autoRejectTimeoutMs: 0,
    dpr: 1,
    viewportWidth: 800,
    viewportHeight: 600,
  };

  test("只有真正的图片加载耗时超过阈值才上报，阈值为 0 时关闭", () => {
    captureMarkPerformance(markPerformance, 300);
    expect(sentry.captureMessage).toHaveBeenCalledTimes(1);
    expect(sentry.captureMessage.mock.calls[0]?.[1]).toMatchObject({
      level: "info",
      fingerprint: ["mark-performance"],
      extra: expect.objectContaining({
        loadMs: 500,
        preloadMs: 80,
        decisionMs: 1200,
        markRequestMs: 40,
      }),
    });

    vi.clearAllMocks();
    captureMarkPerformance({ ...markPerformance, loadMs: 300 }, 300);
    expect(sentry.captureMessage).not.toHaveBeenCalled();

    vi.clearAllMocks();
    captureMarkPerformance(markPerformance, 0);
    expect(sentry.captureMessage).not.toHaveBeenCalled();

    captureMarkPerformance(markPerformance, null);
    expect(sentry.captureMessage).not.toHaveBeenCalled();

    captureMarkPerformance(markPerformance, undefined);
    expect(sentry.captureMessage).not.toHaveBeenCalled();
  });

  test("决策与请求耗时再长也不触发阈值，用户思考时间不算加载慢", () => {
    captureMarkPerformance(
      { ...markPerformance, loadMs: 100, decisionMs: 60_000, markRequestMs: 5_000 },
      300,
    );

    expect(sentry.captureMessage).not.toHaveBeenCalled();
  });

  test("没有加载耗时不触发阈值", () => {
    captureMarkPerformance({ ...markPerformance, loadMs: undefined }, 300);

    expect(sentry.captureMessage).not.toHaveBeenCalled();
  });

  test("初始化时注入官方 Vue 集成、release 与发送前脱敏钩子", () => {
    const app = { marker: "app" } as never;
    initTelemetry("https://key@example.com/1", app);

    const options = sentry.init.mock.calls[0]?.[0];
    expect(sentry.vueIntegration).toHaveBeenCalledWith(
      expect.objectContaining({ app, attachProps: false }),
    );
    expect(options).toMatchObject({
      integrations: [expect.objectContaining({ name: "Vue" })],
      release: expect.any(String),
    });
    expect(options?.release).not.toBe("");
    expect(options?.beforeSend).toBeTypeOf("function");
  });
});

describe("查看器显示链路埋点", () => {
  const IMAGE_ID = "img:secret-image-id";
  const SESSION_ID = "session-secret-id";

  beforeEach(() => {
    vi.clearAllMocks();
  });

  test("成功阶段和因分辨率变化中止的 HEAD 失败只写面包屑", () => {
    captureViewerEvent({ stage: "url-tier-changed", imageId: IMAGE_ID, urlTier: "url1024" });
    captureViewerEvent({ stage: "load-started", imageId: IMAGE_ID });
    captureViewerEvent({ stage: "load-succeeded", imageId: IMAGE_ID, durationMs: 120 });
    captureViewerEvent({
      stage: "head-preload-failed",
      imageId: IMAGE_ID,
      isAborted: true,
      errorClass: "network",
    });
    captureViewerEvent({ stage: "head-preload-succeeded", imageId: IMAGE_ID });
    captureViewerEvent({ stage: "decode-succeeded", imageId: IMAGE_ID, durationMs: 80 });

    expect(sentry.addBreadcrumb).toHaveBeenCalledTimes(6);
    expect(sentry.addBreadcrumb.mock.calls.map((call) => call[0]?.category)).toEqual(
      Array.from({ length: 6 }, () => "viewer-display"),
    );
    expect(sentry.addBreadcrumb.mock.calls[3]?.[0]?.message).toBe(
      "viewer-display:head-preload-failed",
    );
    expect(sentry.addBreadcrumb.mock.calls[5]?.[0]?.message).toBe(
      "viewer-display:decode-succeeded",
    );
    expect(sentry.captureMessage).not.toHaveBeenCalled();
  });

  test("四类失败各自上报带阶段指纹的 error 事件", () => {
    const stages = [
      "load-failed",
      "head-preload-failed",
      "decode-failed",
      "session-reused-without-load",
    ] as const;

    for (const stage of stages) {
      captureViewerEvent({ stage, imageId: IMAGE_ID, sessionId: SESSION_ID, errorClass: "local" });
    }

    expect(sentry.captureMessage).toHaveBeenCalledTimes(stages.length);
    expect(sentry.captureMessage.mock.calls.map((call) => call[1]?.fingerprint)).toEqual(
      stages.map((stage) => ["viewer-display", stage]),
    );
    expect(sentry.captureMessage.mock.calls.every((call) => call[1]?.level === "error")).toBe(true);
    expect(sentry.addBreadcrumb).not.toHaveBeenCalled();
  });

  test("不透明 ID 在离开客户端前包装，发送前脱敏后同事件内可比较", () => {
    captureViewerEvent({
      stage: "load-failed",
      imageId: IMAGE_ID,
      sessionId: SESSION_ID,
      errorClass: "network",
    });

    const extra = sentry.captureMessage.mock.calls[0]?.[1]?.extra as Record<string, unknown>;
    expect(extra.imageId).toBe(wrap(IMAGE_ID));
    expect(extra.sessionId).toBe(wrap(SESSION_ID));

    const salt = "00112233445566778899aabbccddeeff";
    const scrubbed = scrubEvent({ extra }, salt).extra as Record<string, unknown>;
    expect(JSON.stringify(scrubbed)).not.toContain(IMAGE_ID);
    expect(JSON.stringify(scrubbed)).not.toContain(SESSION_ID);
    expect(scrubbed.imageId).toBe(`!${pseudonymize(IMAGE_ID, salt)}`);
    expect(scrubbed.sessionId).toBe(`!${pseudonymize(SESSION_ID, salt)}`);
  });

  test("未配置 DSN 时不初始化 SDK，捕获调用仍不抛错", () => {
    const app = {} as never;
    expect(() => initTelemetry("", app)).not.toThrow();
    expect(sentry.init).not.toHaveBeenCalled();
    expect(() => captureViewerEvent({ stage: "load-failed", imageId: IMAGE_ID })).not.toThrow();
  });
});

describe("发送前过滤取消噪音", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  function send(event: Record<string, unknown>): unknown {
    initTelemetry("https://key@example.com/1", {} as never);
    const beforeSend = sentry.init.mock.calls[0]?.[0]?.beforeSend as (e: unknown) => unknown;
    return beforeSend(event);
  }

  const cancellation = {
    exception: {
      values: [
        {
          type: "AbortError",
          value: "The operation was aborted.",
          mechanism: {
            type: "auto.browser.global_handlers.onunhandledrejection",
            handled: false,
          },
        },
      ],
    },
  };

  test("丢弃全局未捕获的 Apollo 取消 AbortError", () => {
    expect(send(cancellation)).toBeNull();
  });

  test("保留显式上报的同类 AbortError", () => {
    const event = {
      exception: {
        values: [
          {
            type: "AbortError",
            value: "The operation was aborted.",
            mechanism: { type: "generic" },
          },
        ],
      },
    };

    expect(send(event)).not.toBeNull();
  });

  test("保留其他错误并只替换标记区间", () => {
    const event = {
      exception: {
        values: [{ type: "Error", value: `failed at ${wrap("C:/Users/me/secret")} line 42` }],
      },
      extra: {},
      tags: {},
      contexts: {},
    };

    const result = send(event) as {
      extra: Record<string, unknown>;
      exception: { values: { value: string }[] };
    };

    expect(result).not.toBeNull();
    expect(result.extra.scrubSalt).toEqual(expect.any(String));
    expect(result.exception.values[0]?.value).toContain("failed at !");
    expect(result.exception.values[0]?.value).toContain("line 42");
    expect(result.exception.values[0]?.value).not.toContain("C:/Users/me/secret");
  });
});
