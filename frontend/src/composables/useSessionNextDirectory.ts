import { computed, ref, toValue, type MaybeRefOrGetter } from "vue";
import type { SessionFragment } from "@/graphql/generated";
import useAsyncTask from "./useAsyncTask";
import {
  describeDirectoryNavigationDefinition,
  forgetDirectoryNavigation,
  getDirectoryNavigationPosition,
  queryDirectoryEdge,
  rememberDirectoryNavigation,
  type DirectoryNavigationDefinition,
} from "@/utils/directoryNavigation";
import { classifyNavigationError } from "@/utils/telemetry";
import type {
  CaptureNavigationEvent,
  DecisionBranch,
  NavigationContextSnapshot,
  NavigationCursorContext,
} from "@/utils/telemetry";

export type SessionDirectory = SessionFragment["directory"];

/** 一次决策解析出的后继目录：创建下一会话成功后才把它设为新的当前项 */
interface ResolvedNextDirectory {
  directoryId: string;
  cursor: string;
  definition: DirectoryNavigationDefinition;
}

/** 供预览对比的当前位置键；只用于判断结果是否属于当前预览，不解析游标内容 */
function positionKeyOf(position: { cursor: string; definition: DirectoryNavigationDefinition } | undefined): string | undefined {
  if (!position) return undefined;
  const { filter, orderBy } = describeDirectoryNavigationDefinition(position.definition);
  return JSON.stringify([position.definition.parentId, filter, orderBy, position.cursor]);
}

/**
 * 计算筛选完成后的「下一个目录」。
 *
 * 当前位置与导航定义来自用户从列表选中目录时保存在内存中的上下文：
 * 后继只在同一导航中查询 after + first:1，不读取或刷新目录统计、不在本地排序或补算。
 * 没有内存上下文（历史恢复、直接链接、刷新）时视为没有自动后继，不猜测位置。
 */
export default function useSessionNextDirectory(
  sessionId: MaybeRefOrGetter<string>,
  currentDirectory: MaybeRefOrGetter<SessionDirectory | undefined>,
  capture: CaptureNavigationEvent,
) {
  const currentId = computed(() => toValue(currentDirectory)?.id ?? "");
  const position = computed(() =>
    currentId.value ? getDirectoryNavigationPosition(currentId.value) : undefined,
  );
  const positionKey = computed(() => positionKeyOf(position.value));

  // #region 导航埋点
  let lastDecisionBranch: DecisionBranch = "not-started";

  function cursorContext(): NavigationCursorContext | undefined {
    const current = position.value;
    if (!current) return undefined;
    return {
      cursor: current.cursor,
      ...describeDirectoryNavigationDefinition(current.definition),
    };
  }

  /** 供编排 composable 在失败事件里补齐游标与决策分支 */
  function navigationContext(): NavigationContextSnapshot {
    return {
      cursor: cursorContext(),
      decisionBranch: lastDecisionBranch,
    };
  }

  function trace(
    event: Omit<
      Parameters<CaptureNavigationEvent>[0],
      "sessionId" | "directoryId" | "directoryRelPath"
    >,
  ): void {
    capture({
      sessionId: toValue(sessionId),
      directoryId: currentId.value || undefined,
      directoryRelPath: toValue(currentDirectory)?.relPath,
      ...event,
    });
  }
  // #endregion

  // #region 导航预览
  // 预览只用于展示即将进入的目录，查询失败不影响当前上下文；真正决策时会重新查询并把错误上抛。
  const previewTask = useAsyncTask({
    args: () => {
      const key = positionKey.value;
      return key ? [key] : undefined;
    },
    async task(key, ctx) {
      const current = position.value;
      if (!current || positionKey.value !== key) return undefined;
      const edge = await queryDirectoryEdge(
        {
          id: current.definition.parentId,
          filterBy: current.definition.filterBy,
          orderBy: current.definition.orderBy,
          after: current.cursor,
          first: 1,
        },
        { suppressError: true },
      );
      if (ctx.signal().aborted) return undefined;
      return { key, edge };
    },
  });

  const previewEdge = computed(() => {
    const key = positionKey.value;
    const result = previewTask.result.value;
    if (!key || !result || result.key !== key) return undefined;
    return result.edge;
  });

  // 冻结值带上产生它的会话：SessionView 在路由参数变化时复用，上一会话残留的冻结不得被新会话继承
  const navigationPreview = ref<{ sessionId: string; id: string | undefined }>();

  const frozenPreview = computed(() => {
    const preview = navigationPreview.value;
    return preview !== undefined && preview.sessionId === toValue(sessionId) ? preview : undefined;
  });

  const nextDirectoryId = computed(() =>
    frozenPreview.value ? frozenPreview.value.id : previewEdge.value?.node.id,
  );
  // #endregion

  // #region 决策与提交确认
  let resolvedNextDirectory: ResolvedNextDirectory | undefined;

  /**
   * 解析导航目标：使用当前内存游标在同一导航定义下查询 after + first:1。
   * 任何查询失败（包括失效/非法游标）清理对应上下文后向上抛出，不能伪装成没有后继。
   */
  async function resolveNextDirectory(): Promise<string | undefined> {
    const directoryId = currentId.value;
    const current = position.value;
    const scope = toValue(sessionId);
    const cursorSnapshot = cursorContext();

    navigationPreview.value = {
      sessionId: scope,
      id: frozenPreview.value?.id ?? previewEdge.value?.node.id,
    };

    lastDecisionBranch = "not-started";
    trace({ step: "decision-started", cursor: cursorSnapshot });
    try {
      if (!current) {
        resolvedNextDirectory = undefined;
        lastDecisionBranch = "no-context";
        navigationPreview.value = { sessionId: scope, id: undefined };
        trace({ step: "decision-resolved", decisionBranch: lastDecisionBranch });
        return undefined;
      }

      const edge = await queryDirectoryEdge({
        id: current.definition.parentId,
        filterBy: current.definition.filterBy,
        orderBy: current.definition.orderBy,
        after: current.cursor,
        first: 1,
      });

      if (!edge) {
        resolvedNextDirectory = undefined;
        lastDecisionBranch = "exhausted";
        navigationPreview.value = { sessionId: scope, id: undefined };
        trace({
          step: "decision-resolved",
          decisionBranch: lastDecisionBranch,
          cursor: cursorSnapshot,
        });
        return undefined;
      }

      resolvedNextDirectory = {
        directoryId: edge.node.id,
        cursor: edge.cursor,
        definition: current.definition,
      };
      lastDecisionBranch = "resolved";
      navigationPreview.value = { sessionId: scope, id: edge.node.id };
      trace({
        step: "decision-resolved",
        decisionBranch: lastDecisionBranch,
        nextDirectoryId: edge.node.id,
        cursor: cursorSnapshot,
      });
      return edge.node.id;
    } catch (error) {
      resolvedNextDirectory = undefined;
      // 失效、非法或定义不匹配的游标：只清理本次使用的上下文，随后把错误交给上层与全局提示
      if (current) forgetDirectoryNavigation(directoryId, current.cursor);
      trace({
        step: "decision-failed",
        errorClass: classifyNavigationError(error),
        message: error instanceof Error ? error.message : String(error),
        cursor: cursorSnapshot,
        decisionBranch: lastDecisionBranch,
      });
      if (navigationPreview.value?.sessionId === scope) {
        navigationPreview.value = undefined;
      }
      throw error;
    }
  }

  /**
   * 下一会话创建成功后确认后继边成为新当前项：
   * 只有此时才把后继边游标与同一导航定义保存为后继目录的内存上下文。
   */
  function commitNextDirectory(directoryId: string): void {
    const target = resolvedNextDirectory;
    if (!target || target.directoryId !== directoryId) {
      throw new Error("无法确认下一个目录的导航位置：未解析到匹配的后继边");
    }
    rememberDirectoryNavigation(directoryId, {
      cursor: target.cursor,
      definition: target.definition,
    });
    resolvedNextDirectory = undefined;
  }
  // #endregion

  return {
    nextDirectoryId,
    resolveNextDirectory,
    commitNextDirectory,
    navigationContext,
  };
}
