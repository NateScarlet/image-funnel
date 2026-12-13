import "core-js/actual/disposable-stack";
import { ref, shallowRef, toValue, type MaybeRefOrGetter } from "vue";
import Time from "@/utils/Time";
import useDocumentVisibility from "@/composables/useDocumentVisibility";
import type { ImageAction } from "@/graphql/generated";
import Duration from "@/utils/Duration";
import useNotification from "@/composables/useNotification";
import useSession from "./domain/useSession";

/**
 * 一次标记的耗时归因。
 * 各阶段互相独立，没有测量就留空，绝不用其他阶段的时间冒充。
 */
export interface MarkContext {
  sessionId: string;
  imageId: string;
  /** 相邻两次标记之间的间隔，包含自动排除与用户思考 */
  markIntervalMs: number;
  /** 当时的自动排除设定值（毫秒） */
  autoRejectTimeoutMs: number;
  /** 加载完成到标记之间的决策耗时；被标记图片没有加载记录时缺省 */
  decisionMs?: number;
  /** 标记请求的往返耗时 */
  markRequestMs: number;
}

export interface UseMarkImageOptions {
  /** 当时的自动排除设定值（毫秒）；未开启时传 0 */
  autoRejectTimeoutMs?: MaybeRefOrGetter<number>;
  /**
   * 查询某张图片最近一次加载完成的时间，用于归因决策耗时。
   * 标记目标可能是刚被替换的上一张图，不能只看队列当前图。
   */
  loadedTimeOf?: (imageId: string) => Time | undefined;
}

export default function useMarkImage(
  sessionId: MaybeRefOrGetter<string>,
  loadedAt: MaybeRefOrGetter<Time | undefined>,
  options: UseMarkImageOptions = {},
) {
  const marking = ref(false);
  const lastMarkedAt = shallowRef(Time.now());
  const { lastBecameVisibleAt } = useDocumentVisibility();
  const { show, remove } = useNotification();
  const { markImage: domainMarkImage } = useSession(sessionId);

  /** 服务端记录的用户停留时长：从最近一次标记/回到页面/队列当前图加载完成中较晚者算起 */
  function getDuration(now: Time = Time.now()): Duration {
    const start = Time.max([
      lastMarkedAt.value,
      lastBecameVisibleAt.value,
      toValue(loadedAt) ?? Time.now(),
    ]);
    if (start && start.compare(now) > 0) {
      return Duration.fromMilliseconds(0);
    }
    if (!start) {
      return Duration.fromMilliseconds(0);
    }
    return Duration.fromMilliseconds(now.sub(start));
  }

  /**
   * 标记图片，请求成功后返回本次的耗时归因上下文。
   * 无目标图片或已有标记在途时不发送请求，返回 undefined。
   */
  async function mark(
    imageId: string | undefined,
    action: ImageAction,
  ): Promise<MarkContext | undefined> {
    // 没有显示中的图片即没有目标：直接丢弃，不进入标记中状态也不发请求
    if (!imageId) {
      return undefined;
    }
    if (marking.value) {
      return undefined;
    }
    marking.value = true;
    const now = Time.now();
    const markIntervalMs = Math.max(0, now.sub(lastMarkedAt.value));
    const autoRejectTimeoutMs = toValue(options.autoRejectTimeoutMs) ?? 0;
    // 决策耗时取被标记图片自己的加载记录；没显示过的图片（如批量保留的后续图）没有记录，只能留空
    const markedLoadedAt = options.loadedTimeOf?.(imageId);
    const decisionMs =
      markedLoadedAt === undefined ? undefined : Math.max(0, now.sub(markedLoadedAt));
    const duration = getDuration(now);
    lastMarkedAt.value = now;

    using stack = new DisposableStack();
    stack.defer(() => {
      marking.value = false;
    });

    stack.adopt(
      setTimeout(() => {
        const id = show("正在保存标记，请稍候...", "info", 0);
        stack.adopt(id, remove);
      }, 800),
      clearTimeout,
    );

    const requestStart = Time.now();
    await domainMarkImage(imageId, action, duration.toISOString());
    return {
      sessionId: toValue(sessionId),
      imageId,
      markIntervalMs,
      autoRejectTimeoutMs,
      decisionMs,
      markRequestMs: Math.max(0, Time.now().sub(requestStart)),
    };
  }

  return {
    marking,
    mark,
  };
}
