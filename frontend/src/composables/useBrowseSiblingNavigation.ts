import { computed, shallowRef, toValue, watch, type MaybeRefOrGetter, type Ref } from "vue";
import { isEqual } from "es-toolkit";
import type { DirectoryFilters, DirectoryOrderBy } from "@/graphql/generated";
import useAsyncTask from "@/composables/useAsyncTask";
import { classifyNavigationError } from "@/utils/telemetry";
import {
  DIRECTORY_NAVIGATION_PAGE_SIZE,
  queryDirectoryConnection,
  queryDirectoryEdge,
  readNextDirectoryPageAfter,
  type DirectoryConnection,
  type DirectoryEdge,
  type DirectoryNavigationDefinition,
} from "@/utils/directoryNavigation";

/** 浏览页保留在组件内存中的同级目录导航状态 */
interface BrowseNavigationState extends DirectoryNavigationDefinition {
  /** 当前路由指向的目录；未定位到其边游标时 currentCursor 为空 */
  currentDirectoryId: string;
  /** 当前目录对应边的服务端不透明游标 */
  currentCursor?: string;
  /** 该导航已见过目录的边游标，用于同导航同胞切换时复用而不重开导航 */
  knownCursors: Map<string, string>;
  /** 已沿其继续分页的页尾服务端游标 */
  endCursor: string | null;
  hasNextPage: boolean;
  /** 首屏无游标请求是否已经成功落地，用于识别取消后留下的半初始化状态 */
  firstPageLoaded: boolean;
}

/** 当前游标对应的相邻目录边 */
interface NeighborEdges {
  cursor: string;
  previous?: DirectoryEdge;
  next?: DirectoryEdge;
}

/** 缺省相邻目录结果；不使用 undefined 表示尚未确认 */
const EMPTY_NEIGHBORS: NeighborEdges = { cursor: "" };

function applyConnection(
  target: BrowseNavigationState,
  connection: DirectoryConnection | undefined,
): void {
  if (!connection) {
    target.endCursor = null;
    target.hasNextPage = false;
    return;
  }
  for (const edge of connection.edges) {
    target.knownCursors.set(edge.node.id, edge.cursor);
  }
  target.endCursor = connection.pageInfo.endCursor ?? null;
  target.hasNextPage = connection.pageInfo.hasNextPage;
}

function sameDefinition(
  state: DirectoryNavigationDefinition,
  definition: DirectoryNavigationDefinition,
): boolean {
  return (
    state.parentId === definition.parentId &&
    state.orderBy.field === definition.orderBy.field &&
    state.orderBy.direction === definition.orderBy.direction &&
    isEqual(state.filterBy, definition.filterBy)
  );
}

/**
 * 浏览页同级目录导航：只使用服务端目录导航返回的边与游标。
 * - 无当前导航时以父目录 + 筛选/排序发起无游标新导航，沿 endCursor 分页定位当前目录；
 * - 同一导航内切换同胞保留导航状态与已见边游标；
 * - 相邻项只通过 after/first:1 与 before/last:1 查询，不做本地排序或插入。
 */
export default function useBrowseSiblingNavigation(input: {
  parentId: MaybeRefOrGetter<string | undefined>;
  currentDirectoryId: MaybeRefOrGetter<string>;
  filterBy: MaybeRefOrGetter<DirectoryFilters>;
  orderBy: MaybeRefOrGetter<DirectoryOrderBy>;
  loadingCount?: Ref<number>;
  /** 展示未被全局错误链覆盖的本地失败 */
  showError: (message: string) => void;
}) {
  const definition = computed<DirectoryNavigationDefinition | undefined>(() => {
    const parentId = toValue(input.parentId);
    if (parentId === undefined) return undefined;
    return {
      parentId,
      filterBy: toValue(input.filterBy),
      orderBy: toValue(input.orderBy),
    };
  });

  const definitionKey = computed(() => {
    const current = definition.value;
    return current ? JSON.stringify(current) : undefined;
  });

  const state = shallowRef<BrowseNavigationState>();
  const neighbors = shallowRef<NeighborEdges>();

  /** 清空失效导航状态；不会清理已经切换到其他导航的状态 */
  function clearState(target?: BrowseNavigationState): void {
    if (target && state.value !== target) return;
    state.value = undefined;
    neighbors.value = undefined;
  }

  async function locateCurrentDirectory(signal: AbortSignal): Promise<void> {
    const targetDefinition = definition.value;
    const targetId = toValue(input.currentDirectoryId);
    if (!targetDefinition || !definitionKey.value) return;
    if (!targetId) return;

    let current = state.value;
    if (!current || !sameDefinition(current, targetDefinition) || !current.firstPageLoaded) {
      neighbors.value = undefined;
      current = {
        parentId: targetDefinition.parentId,
        filterBy: targetDefinition.filterBy,
        orderBy: targetDefinition.orderBy,
        currentDirectoryId: targetId,
        knownCursors: new Map(),
        endCursor: null,
        hasNextPage: false,
        firstPageLoaded: false,
      };
      state.value = current;
      try {
        // 无 after/before：发起一份新导航；取消时保留未完成标记，下一次定位会重新开新导航
        const firstPage = await queryDirectoryConnection({
          id: targetDefinition.parentId,
          filterBy: targetDefinition.filterBy,
          orderBy: targetDefinition.orderBy,
          first: DIRECTORY_NAVIGATION_PAGE_SIZE,
        });
        if (signal.aborted) return;
        if (state.value !== current) return;
        applyConnection(current, firstPage);
        current.firstPageLoaded = true;
      } catch (error) {
        if (!signal.aborted) clearState(current);
        throw error;
      }
    }

    // 同一导航内切换：若目标目录已在已见边中，直接沿用其边游标
    if (current.currentDirectoryId !== targetId || current.currentCursor === undefined) {
      neighbors.value = undefined;
      current = {
        ...current,
        currentDirectoryId: targetId,
        currentCursor: current.knownCursors.get(targetId),
      };
      state.value = current;
    }

    // 目标尚未见过：沿服务端 endCursor 在本次导航内继续向后分页
    while (!signal.aborted && current.currentCursor === undefined && current.hasNextPage) {
      if (!current.endCursor) {
        clearState(current);
        throw new Error("目录导航缺少继续分页所需的 endCursor");
      }
      let page: DirectoryConnection | undefined;
      try {
        page = await queryDirectoryConnection({
          id: targetDefinition.parentId,
          filterBy: targetDefinition.filterBy,
          orderBy: targetDefinition.orderBy,
          after: current.endCursor,
          first: DIRECTORY_NAVIGATION_PAGE_SIZE,
        });
      } catch (error) {
        if (!signal.aborted) clearState(current);
        throw error;
      }
      if (signal.aborted) return;
      if (state.value !== current) return;
      const previousEnd = current.endCursor;
      let nextEnd: string | undefined;
      try {
        nextEnd = readNextDirectoryPageAfter(page, previousEnd);
      } catch (error) {
        clearState(current);
        throw error;
      }
      applyConnection(current, page);
      current.endCursor = nextEnd ?? null;
      current = {
        ...current,
        currentDirectoryId: targetId,
        currentCursor: current.knownCursors.get(targetId),
      };
      state.value = current;
    }
  }

  function reportLocalTaskError(error: unknown): void {
    // GraphQL 与链路错误已由全局 ErrorLink 提示；本地错误必须让用户看见，不能只留日志
    if (classifyNavigationError(error) === "local") {
      input.showError(error instanceof Error ? error.message : String(error));
    }
  }

  const locationTask = useAsyncTask({
    args: () => {
      const key = definitionKey.value;
      const targetId = toValue(input.currentDirectoryId);
      return key && targetId ? [key, targetId] : undefined;
    },
    task: (_key, _targetId, ctx) => locateCurrentDirectory(ctx.signal()),
    loadingCount: input.loadingCount,
  });
  watch(
    locationTask.error,
    (error) => {
      if (error !== undefined) reportLocalTaskError(error);
    },
    { flush: "sync" },
  );

  // 当前目录边的相邻项查询：上一项用 before+last:1，下一项用 after+first:1
  const neighborTask = useAsyncTask({
    loadingCount: input.loadingCount,
    args: () => {
      const current = state.value;
      const key = definitionKey.value;
      if (!current || !key || current.currentCursor === undefined) return undefined;
      return [key, current.currentDirectoryId, current.currentCursor];
    },
    async task(_key, _directoryId, cursor, ctx) {
      const current = state.value;
      if (!current || current.currentCursor !== cursor) return;
      const definitionNow: DirectoryNavigationDefinition = {
        parentId: current.parentId,
        filterBy: current.filterBy,
        orderBy: current.orderBy,
      };
      const signal = ctx.signal();
      try {
        const [previous, next] = await Promise.all([
          queryDirectoryEdge({
            id: definitionNow.parentId,
            filterBy: definitionNow.filterBy,
            orderBy: definitionNow.orderBy,
            before: cursor,
            last: 1,
          }),
          queryDirectoryEdge({
            id: definitionNow.parentId,
            filterBy: definitionNow.filterBy,
            orderBy: definitionNow.orderBy,
            after: cursor,
            first: 1,
          }),
        ]);
        if (signal.aborted) return;
        const latest = state.value;
        if (!latest || latest.currentCursor !== cursor) return;
        if (previous) latest.knownCursors.set(previous.node.id, previous.cursor);
        if (next) latest.knownCursors.set(next.node.id, next.cursor);
        neighbors.value = { cursor, previous, next };
      } catch (error) {
        if (!signal.aborted) {
          const latest = state.value;
          if (latest && latest.currentCursor === cursor) {
            clearState(latest);
          }
        }
        throw error;
      }
    },
  });
  watch(
    neighborTask.error,
    (error) => {
      if (error !== undefined) reportLocalTaskError(error);
    },
    { flush: "sync" },
  );

  const matchedNeighbors = computed(() => {
    const current = state.value;
    const loaded = neighbors.value;
    if (!current?.currentCursor || !loaded || loaded.cursor !== current.currentCursor) {
      return EMPTY_NEIGHBORS;
    }
    return loaded;
  });

  return {
    previousSibling: computed(() => matchedNeighbors.value.previous?.node),
    nextSibling: computed(() => matchedNeighbors.value.next?.node),
    currentCursor: computed(() => state.value?.currentCursor),
  };
}
