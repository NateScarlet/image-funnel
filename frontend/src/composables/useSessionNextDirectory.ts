import { computed, ref, toValue, watch, type MaybeRefOrGetter } from "vue";
import type { SessionFragment } from "@/graphql/generated";
import useAsyncTask from "./useAsyncTask";
import { currentSelectionNavigationDefinition } from "./useDirectorySelectionFilters";
import useNotification from "./useNotification";
import {
  describeDirectoryNavigationDefinition,
  findDirectoryNavigationPosition,
  isDirectoryNavigationCursorError,
  queryDirectoryEdge,
  type DirectoryNavigationDefinition,
  type DirectoryNavigationStore,
} from "@/utils/directoryNavigation";
import { DirectoryPageWaitCancelledError } from "@/utils/directoryPageWaitCancelled";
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

/** 缺失位置时的一次定位尝试：同一目录在定位完成前不重复创建导航 */
interface PositionLookup {
  key: string;
  promise: Promise<void>;
}

/** 供预览对比的当前位置键；只用于判断结果是否属于当前预览，不解析游标内容 */
function positionKeyOf(
  position: { cursor: string; definition: DirectoryNavigationDefinition } | undefined,
): string | undefined {
  if (!position) return undefined;
  const { filter, orderBy } = describeDirectoryNavigationDefinition(position.definition);
  return JSON.stringify([position.definition.parentId, filter, orderBy, position.cursor]);
}

/**
 * 计算筛选完成后的「下一个目录」。
 *
 * 当前位置与导航定义来自用户从列表选中目录时保存在内存中的上下文：
 * 会话首次进入（含直接链接、刷新、历史恢复）时若没有记录，会先在父目录的当前选择导航
 * 中定位并记录该目录的游标；此后后继只在同一导航中查询 after + first:1，
 * 不读取或刷新目录统计、不在本地排序或补算。
 */
export default function useSessionNextDirectory(
  sessionId: MaybeRefOrGetter<string>,
  currentDirectory: MaybeRefOrGetter<SessionDirectory | undefined>,
  capture: CaptureNavigationEvent,
  directoryNavigation: DirectoryNavigationStore,
) {
  const currentId = computed(() => toValue(currentDirectory)?.id ?? "");
  const position = computed(() =>
    currentId.value ? directoryNavigation.get(currentId.value) : undefined,
  );
  const positionKey = computed(() => positionKeyOf(position.value));

  // #region 导航位置补齐
  // 当前目录没有记录位置时，入场后立即在父目录的选择导航中定位并记录其边游标；
  // 该导航随后被预览与后继决策复用，避免在完成时重新查询列表而换到另一份随机前缀的导航。
  let positionLookup: PositionLookup | undefined;

  /** 定位键：目录或父目录变化后必须重新定位 */
  function directoryLocationKey(): string | undefined {
    const directory = toValue(currentDirectory);
    if (!directory?.id || !directory.parentId) return undefined;
    return JSON.stringify([directory.id, directory.parentId]);
  }

  function ensureCurrentDirectoryPosition(): Promise<void> {
    const directory = toValue(currentDirectory);
    const key = directoryLocationKey();
    if (!directory?.parentId || !key) return Promise.resolve();
    if (positionLookup?.key === key) return positionLookup.promise;
    // 已有位置时记下已完成的定位结果，避免同一目录重复定位；游标失效清理时会一并让该记录失效
    if (directoryNavigation.get(directory.id)) {
      positionLookup = { key, promise: Promise.resolve() };
      return positionLookup.promise;
    }

    const lookup: PositionLookup = {
      key,
      promise: findDirectoryNavigationPosition(
        directory.id,
        currentSelectionNavigationDefinition(directory.parentId),
      ).then((found) => {
        // 定位期间目录可能已通过点选或后继推进获得更新的位置，不能再用旧导航覆盖
        if (found && !directoryNavigation.get(directory.id)) {
          directoryNavigation.remember(directory.id, found);
        }
      }),
    };
    // 定位失败时清掉失败记录，让完成决策可以重新尝试；拒绝仍由原 promise 交给调用方
    void lookup.promise.then(undefined, () => {
      if (positionLookup === lookup) positionLookup = undefined;
    });
    positionLookup = lookup;
    return lookup.promise;
  }

  // 会话一出现就补齐位置，完成视图才能及时预览并决策同一导航中的下一个目录
  const { showError } = useNotification();
  watch(
    directoryLocationKey,
    () => {
      void ensureCurrentDirectoryPosition().catch((error: unknown) => {
        const errorClass = classifyNavigationError(error);
        // GraphQL 与链路错误已由全局 ErrorLink 提示；其余错误必须在本地提示，不能静默失败
        if (errorClass === "local") {
          showError(error instanceof Error ? error.message : String(error));
        }
      });
    },
    { immediate: true },
  );
  // #endregion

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
   * 查询失败必须向上抛出，不能伪装成没有后继；只有游标类错误丢弃当前位置并允许下次重新定位。
   */
  async function resolveNextDirectory(): Promise<string | undefined> {
    const directoryId = currentId.value;
    const scope = toValue(sessionId);
    const locationKey = directoryLocationKey();

    navigationPreview.value = {
      sessionId: scope,
      id: frozenPreview.value?.id ?? previewEdge.value?.node.id,
    };

    lastDecisionBranch = "not-started";
    let cursorSnapshot = cursorContext();
    trace({ step: "decision-started", cursor: cursorSnapshot });
    try {
      await ensureCurrentDirectoryPosition();
      // 定位可能包含多次顺序分页请求，期间目录或会话切换后旧决策必须作废
      if (currentId.value !== directoryId) {
        throw new DirectoryPageWaitCancelledError("目录导航决策已取消：当前目录已切换");
      }
      const current = directoryNavigation.get(directoryId);
      cursorSnapshot = cursorContext();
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
      const errorClass = classifyNavigationError(error);
      // 取消不是失败：保留当前目录的导航上下文，由上层静默结束
      if (isDirectoryNavigationCursorError(error)) {
        // 只有游标失效才丢弃对应位置；瞬时网络或链路错误必须保留它，让下一次决策用同一游标重试
        const queriedCursor = cursorSnapshot?.cursor;
        if (queriedCursor) directoryNavigation.forget(directoryId, queriedCursor);
        // 清理后让同一目录的定位结果失效，下一次决策会重新发起无游标查询
        if (positionLookup?.key === locationKey) positionLookup = undefined;
      }
      trace({
        step: "decision-failed",
        errorClass,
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
    directoryNavigation.remember(directoryId, {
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
