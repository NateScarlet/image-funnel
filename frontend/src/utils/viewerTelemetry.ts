import { isViewerFailureEvent, type CaptureViewerEvent } from "./telemetry";

/**
 * 一次查看器挂载内的去重：同一「会话 + 图片 + URL 档位」最多产生一条失败事件；
 * 成功与中止只写面包屑，不参与去重，直接转发。
 */
export function createViewerReporter(capture: CaptureViewerEvent): CaptureViewerEvent {
  const reportedFailureKeys = new Set<string>();

  return (event) => {
    if (isViewerFailureEvent(event)) {
      const key = [event.sessionId ?? "", event.imageId ?? "", event.urlTier ?? ""].join("\u0000");
      if (reportedFailureKeys.has(key)) return;
      reportedFailureKeys.add(key);
    }
    capture(event);
  };
}
