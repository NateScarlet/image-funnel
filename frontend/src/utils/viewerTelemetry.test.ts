import { describe, expect, test, vi } from "vitest";
import { createViewerReporter } from "./viewerTelemetry";
import type { ViewerEvent } from "./telemetry";

const KEY_BASE = { sessionId: "session-1", imageId: "img-1", urlTier: "url1024" };

describe("createViewerReporter 一次挂载内去重", () => {
  test("同一会话+图片+档位最多一条失败事件，无论阶段类型", () => {
    const capture = vi.fn();
    const report = createViewerReporter(capture);

    report({ ...KEY_BASE, stage: "load-failed", errorClass: "network" });
    report({ ...KEY_BASE, stage: "decode-failed", errorClass: "decode" });
    report({ ...KEY_BASE, stage: "session-reused-without-load" });

    expect(capture).toHaveBeenCalledTimes(1);
    const firstEvent = capture.mock.calls[0]?.[0] as ViewerEvent | undefined;
    expect(firstEvent?.stage).toBe("load-failed");
  });

  test("不同会话、图片或档位各自产生失败事件", () => {
    const capture = vi.fn();
    const report = createViewerReporter(capture);

    report({ ...KEY_BASE, stage: "load-failed" });
    report({ ...KEY_BASE, stage: "load-failed", sessionId: "session-2" });
    report({ ...KEY_BASE, stage: "load-failed", imageId: "img-2" });
    report({ ...KEY_BASE, stage: "load-failed", urlTier: "url512" });

    expect(capture).toHaveBeenCalledTimes(4);
  });

  test("成功与中止不参与去重，原样转发", () => {
    const capture = vi.fn();
    const report = createViewerReporter(capture);

    report({ ...KEY_BASE, stage: "load-succeeded" });
    report({ ...KEY_BASE, stage: "load-succeeded" });
    report({ ...KEY_BASE, stage: "head-preload-failed", isAborted: true });
    report({ ...KEY_BASE, stage: "head-preload-failed", isAborted: true });
    // 成功与中止不占用失败去重位：随后仍可上报同 key 的失败
    report({ ...KEY_BASE, stage: "load-failed" });
    report({ ...KEY_BASE, stage: "load-failed" });

    expect(capture).toHaveBeenCalledTimes(5);
  });
});
