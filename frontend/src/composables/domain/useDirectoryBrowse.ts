import { computed, onScopeDispose, shallowReactive, toValue, watch, type MaybeRefOrGetter, type Ref } from "vue";
import useQuery from "@/graphql/utils/useQuery";
import useSubscription from "@/graphql/utils/useSubscription";
import useRelayConnection from "@/composables/useRelayConnection";
import client from "@/graphql/client";
import {
  BrowseDirectoriesDocument,
  DirectoryChangedDocument,
  DirectoryStatsDocument,
  type BrowseDirectoriesQuery,
  type BrowseDirectoriesQueryVariables,
  type DirectoryFragment,
  type DirectoryStatsFragment,
  type DirectoryStatsQuery,
} from "@/graphql/generated";
import { debounce, isEqual } from "es-toolkit";
import toStableValue from "@/utils/toStableValue";
import type { RelayConnection } from "@/utils/isRelayConnection";
import { DirectoryPageWaitCancelledError } from "@/utils/directoryPageWaitCancelled";

/** 服务端返回的目录边：目录本身与其所属导航的不透明游标 */
export interface LoadedDirectory {
  dir: DirectoryFragment;
  cursor: string;
}

/**
 * 目录连接查询：顺序与成员完全由服务端导航决定，客户端只保存每条边的服务端游标。
 * 不带 after/before 的变量会创建新导航；加载更多只沿 pageInfo.endCursor 向后追加。
 */
export default function useDirectoryBrowse(
  variables: MaybeRefOrGetter<BrowseDirectoriesQueryVariables | undefined>,
  options?: { loadingCount?: Ref<number> },
) {
  const loadingCount = options?.loadingCount;

  const DEFAULT_PAGE_SIZE = 100;

  // schema 不再为 first 提供默认值：正向取页必须显式给出页大小，反向取页则不带 first
  const queryVariables = computed<BrowseDirectoriesQueryVariables | undefined>(() => {
    const value = toValue(variables);
    if (!value || value.last != null) return value;
    return { ...value, first: value.first ?? DEFAULT_PAGE_SIZE };
  });

  const { data: directoriesData, query: directoriesQuery } = useQuery(BrowseDirectoriesDocument, {
    variables: queryVariables,
    loadingCount,
  });

  const currentDirectory = computed(() => {
    const node = directoriesData.value?.node;
    return node?.__typename === "Directory" ? node : undefined;
  });

  // 已加载边保持服务端顺序，每条边携带自己的不透明游标
  const directoryEdges = computed(() => currentDirectory.value?.directoriesV2.edges ?? []);

  const directoryConnection = useRelayConnection(
    () =>
      directoriesData.value?.node?.__typename === "Directory"
        ? directoriesData.value.node.directoriesV2
        : undefined,
    () => directoriesQuery,
    {
      // before 需与 last 搭配，页大小沿用查询的 first
      backwardPageSize: () => queryVariables.value?.first ?? DEFAULT_PAGE_SIZE,
    },
  );

  /** 已加载目录及其边游标，严格按服务端返回顺序排列 */
  const directories = computed<LoadedDirectory[]>(() =>
    directoryEdges.value.map((edge) => ({ dir: edge.node, cursor: edge.cursor })),
  );

  // #region 取页结果可见性
  // fetchMore 的 promise 在合并结果写入缓存之后、ObservableQuery 广播之前 resolve，
  // 此刻响应式数据仍是旧页。消费者若在取页返回时立刻读取已加载目录，
  // 会把「结果尚未广播」误判成「分页没有推进」。
  // 因此以缓存中已合并的连接为目标，等响应式数据追平后才让 fetchMore 返回。

  /** 进行中的取页等待的结束函数；等待期间作用域销毁或变量切换必须把它们结束掉 */
  const pendingPageWaitEnds = new Set<(reason?: Error) => void>();
  /** 查询变量每切换一次就失效一批等待：旧的合并目标属于旧变量，不再适用 */
  let pageWaitVariablesVersion = 0;
  /** 作用域已销毁：此后不再依赖广播，也不应继续等待 */
  let pageScopeDisposed = false;

  function endPendingPageWaits(reason?: Error): void {
    for (const end of pendingPageWaitEnds) end(reason);
    pendingPageWaitEnds.clear();
  }

  onScopeDispose(() => {
    pageScopeDisposed = true;
    // 作用域销毁后没有消费者，结束等待而不是让 promise 永久悬挂
    endPendingPageWaits(new DirectoryPageWaitCancelledError("目录取页等待已取消：作用域已销毁"));
  });

  // 变量切换后，旧变量的合并目标永远不会出现在新数据里，必须结束等待
  watch(queryVariables, () => {
    pageWaitVariablesVersion += 1;
    endPendingPageWaits(new DirectoryPageWaitCancelledError("目录取页等待已取消：查询变量已切换"));
  });

  /** 读取缓存中当前查询的连接；fetchMore 返回时缓存已包含合并后的页 */
  function readMergedConnection(): RelayConnection<DirectoryFragment> | undefined {
    const data = client.readQuery<BrowseDirectoriesQuery>({
      query: BrowseDirectoriesDocument,
      variables: directoriesQuery.variables as BrowseDirectoriesQueryVariables,
    });
    const node = data?.node;
    return node?.__typename === "Directory" ? node.directoriesV2 : undefined;
  }

  /** 已合并的连接是否已经在响应式数据中可见：边数与页边界必须一致 */
  function isMergedConnectionVisible(expected: RelayConnection<DirectoryFragment>): boolean {
    const visible = currentDirectory.value?.directoriesV2;
    if (!visible) return false;

    return (
      (expected.edges?.length ?? 0) === (visible.edges?.length ?? 0) &&
      isEqual(expected.pageInfo ?? null, visible.pageInfo ?? null)
    );
  }

  /** 取一页，并在合并结果对消费者可见后返回 */
  async function fetchVisiblePage(direction?: "forward" | "backward"): Promise<void> {
    // 作用域销毁后没有消费者，也不应再发起请求
    if (pageScopeDisposed)
      throw new DirectoryPageWaitCancelledError("目录取页等待已取消：作用域已销毁");

    const variablesVersion = pageWaitVariablesVersion;
    await directoryConnection.fetchMore(direction);

    // 取页期间变量切换：本次合并结果属于旧变量，不能报告为「新页可见」
    if (variablesVersion !== pageWaitVariablesVersion) {
      throw new DirectoryPageWaitCancelledError("目录取页等待已取消：查询变量已切换");
    }
    // 取页期间作用域销毁：同样属于取消，等待目标已无人消费
    if (pageScopeDisposed) {
      throw new DirectoryPageWaitCancelledError("目录取页等待已取消：作用域已销毁");
    }

    const merged = readMergedConnection();
    // 缓存读不到合并结果说明无法判断新页是否可见，不能按旧页静默返回
    if (!merged) throw new Error("目录分页的合并结果无法从缓存读取");
    if (isMergedConnectionVisible(merged)) return;

    // 等 Apollo 广播把合并结果推送到响应式数据；不依赖固定延时
    await new Promise<void>((resolve, reject) => {
      let settled = false;
      function finish(reason?: Error): void {
        if (settled) return;
        settled = true;
        stopWatch();
        pendingPageWaitEnds.delete(cancel);
        if (reason) reject(reason);
        else resolve();
      }
      const cancel = (reason?: Error) => finish(reason);
      const stopWatch = watch(
        () => currentDirectory.value?.directoriesV2,
        () => {
          if (isMergedConnectionVisible(merged)) finish();
        },
      );
      pendingPageWaitEnds.add(cancel);
      // 注册后再复查一次：广播可能恰好在创建 watcher 之前落地
      if (isMergedConnectionVisible(merged)) finish();
    });
  }
  // #endregion

  return {
    currentDirectory,
    directories,
    edges: directoryEdges,
    query: directoriesQuery,
    data: directoriesData,
    pageInfo: directoryConnection.pageInfo,
    hasNextPage: computed(() => directoryConnection.pageInfo.value.hasNextPage),
    hasPreviousPage: computed(() => directoryConnection.pageInfo.value.hasPreviousPage),
    fetchMore: fetchVisiblePage,
  };
}

// #region 目录统计信息（仅用于封面、进度与角标展示）

const loadingStates = shallowReactive<Record<string, number>>({});

function useStats(directoryId: MaybeRefOrGetter<string>, loadingCount?: Ref<number>) {
  const { data, refresh } = useQuery(DirectoryStatsDocument, {
    variables: () => ({ id: toValue(directoryId) }),
    loadingCount,
    fetchPolicy: "cache-first",
    context: { transport: "batch-http:direcotry-stats" },
  });

  const debouncedRefetch = debounce(() => {
    void refresh();
  }, 1000);

  useSubscription(DirectoryChangedDocument, {
    variables: () => ({ id: [toValue(directoryId)] }),
    onNext: (result) => {
      const changedId = result.data?.directoryChanged.id;
      if (changedId === toValue(directoryId)) {
        debouncedRefetch();
      }
    },
  });

  return data;
}

export function useDirectoryStats() {
  function isStatsLoading(directoryId: string): boolean {
    return (loadingStates[directoryId] || 0) > 0;
  }

  const stack = new DisposableStack();
  onScopeDispose(() => stack.dispose());

  const statsCache = shallowReactive(new Map<string, DirectoryStatsFragment | undefined>());

  function getCachedStats(directoryId: string): DirectoryStatsFragment | undefined {
    if (!statsCache.has(directoryId)) {
      const initialNode = client.readQuery({
        query: DirectoryStatsDocument,
        variables: { id: directoryId },
      })?.node;
      // eslint-disable-next-line no-underscore-dangle
      const initial = initialNode?.__typename === "Directory" ? initialNode.stats : undefined;
      statsCache.set(directoryId, initial || undefined);

      stack.adopt(
        client
          .watchQuery({
            query: DirectoryStatsDocument,
            variables: { id: directoryId },
            fetchPolicy: "cache-only",
          })
          .subscribe((result) => {
            const node = (result.data as unknown as DirectoryStatsQuery)?.node;
            statsCache.set(
              directoryId,
              toStableValue(
                (node?.__typename === "Directory" ? node.stats : undefined) || undefined,
                statsCache.get(directoryId),
              ),
            );
          }),
        (i) => i.unsubscribe(),
      );
    }
    return statsCache.get(directoryId);
  }

  /**
   * 拉取单个目录的最新统计，并同步进响应式统计缓存（仅展示使用）。
   */
  async function refreshStats(directoryId: string): Promise<void> {
    getCachedStats(directoryId);

    const { data } = await client.query({
      query: DirectoryStatsDocument,
      variables: { id: directoryId },
      fetchPolicy: "network-only",
      context: { transport: "batch-http:direcotry-stats" },
    });

    const node = data?.node;
    const fresh = node?.__typename === "Directory" ? node.stats : undefined;
    statsCache.set(directoryId, toStableValue(fresh || undefined, statsCache.get(directoryId)));
  }

  /** 刷新指定目录的统计，返回未能刷新的原因（仅展示使用）。 */
  async function refetchStats(directoryIds: string[], signal?: AbortSignal): Promise<unknown[]> {
    const failures: unknown[] = [];

    directoryIds.forEach((id) => {
      loadingStates[id] = (loadingStates[id] || 0) + 1;
    });

    using batchStack = new DisposableStack();
    const queue = batchStack.adopt([...directoryIds], (q) => {
      q.forEach((id) => {
        loadingStates[id] = (loadingStates[id] || 0) - 1;
      });
    });

    while (queue.length > 0) {
      if (signal?.aborted) return failures;
      const batch = queue.splice(0, 5);

      const settled = await Promise.allSettled(
        batch.map(async (id) => {
          try {
            await refreshStats(id);
          } finally {
            loadingStates[id] = (loadingStates[id] || 0) - 1;
          }
        }),
      );
      for (const result of settled) {
        if (result.status === "rejected") failures.push(result.reason);
      }
    }

    return failures;
  }

  return { useStats, getCachedStats, refetchStats, isStatsLoading };
}

// #endregion
