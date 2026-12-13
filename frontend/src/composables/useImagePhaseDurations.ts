import { toValue, type MaybeRefOrGetter } from "vue";
import type { ViewerEvent } from "@/utils/telemetry";

/** 单张图片由查看器测得的阶段耗时 */
export interface ImagePhaseDurations {
  /** <img> 从开始加载到可显示的耗时 */
  loadMs?: number;
  /** 预载阶段从 HEAD 发起到下载并解码完成的耗时 */
  preloadMs?: number;
}

interface PhaseBuffer {
  sessionId: string;
  durations: Map<string, ImagePhaseDurations>;
}

/** 只保留最近查看的图片，避免长会话无限增长 */
const MAX_ENTRIES = 64;

/**
 * 暂存查看器阶段耗时，供标记时按图片 ID 归因。
 * 状态按会话隔离：SessionView 会被 KeepAlive 复用，上一会话的测量不得用于新会话。
 */
export default function useImagePhaseDurations(sessionId: MaybeRefOrGetter<string>) {
  let buffer: PhaseBuffer | undefined;

  function current(): PhaseBuffer {
    const id = toValue(sessionId);
    if (buffer?.sessionId !== id) {
      buffer = { sessionId: id, durations: new Map() };
    }
    return buffer;
  }

  function record(event: ViewerEvent): void {
    if (event.imageId === undefined || event.durationMs === undefined) {
      return;
    }
    // 事件自带会话：不属于当前会话的测量不进入本会话的归因
    if (event.sessionId !== toValue(sessionId)) {
      return;
    }
    const durations = current().durations;
    const entry = durations.get(event.imageId) ?? {};
    if (event.stage === "load-succeeded") {
      entry.loadMs = event.durationMs;
    } else if (event.stage === "decode-succeeded") {
      entry.preloadMs = event.durationMs;
    } else {
      return;
    }
    // 重新插入以维持最近使用顺序，容量不足时淘汰最旧的图片
    durations.delete(event.imageId);
    durations.set(event.imageId, entry);
    if (durations.size > MAX_ENTRIES) {
      const oldest = durations.keys().next();
      if (!oldest.done) {
        durations.delete(oldest.value);
      }
    }
  }

  function lookup(imageId: string): ImagePhaseDurations | undefined {
    const entry = current().durations.get(imageId);
    return entry ? { ...entry } : undefined;
  }

  return { record, lookup };
}
