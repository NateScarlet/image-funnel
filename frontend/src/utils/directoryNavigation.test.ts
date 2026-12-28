import { beforeEach, describe, expect, test, vi } from "vitest";
import { DirectoryOrderField, OrderDirection } from "@/graphql/generated";
import {
  browseDirectoryOrder,
  buildBrowseDirectoryFilter,
  buildSelectionDirectoryFilter,
  createDirectoryNavigationStore,
  describeDirectoryNavigationDefinition,
  findDirectoryNavigationPosition,
  selectionDirectoryOrder,
} from "./directoryNavigation";

const mocks = vi.hoisted(() => ({ queryMock: vi.fn() }));
vi.mock("@/graphql/utils/query", () => ({ default: mocks.queryMock }));

beforeEach(() => {
  vi.clearAllMocks();
});

describe("目录导航定义", () => {
  test("使用显式渐进排序方向", () => {
    expect(selectionDirectoryOrder).toEqual({
      field: DirectoryOrderField.PROGRESSIVE_LATEST_IMAGE_TIME,
      direction: OrderDirection.ASC,
    });
    expect(browseDirectoryOrder).toEqual({
      field: DirectoryOrderField.PROGRESSIVE_LATEST_IMAGE_TIME,
      direction: OrderDirection.DESC,
    });
  });

  test("创建筛选列表：非搜索翻译 selection，搜索忽略开关只传 query", () => {
    expect(
      buildSelectionDirectoryFilter({
        query: "  ",
        showCompleted: true,
        showSmallUnrated: false,
        minUnratedCount: 3,
      }),
    ).toEqual({
      selection: { showCompleted: true, showSmallUnrated: false, minUnratedCount: 3 },
    });
    expect(
      buildSelectionDirectoryFilter({
        query: "  Alpha  ",
        showCompleted: false,
        showSmallUnrated: false,
        minUnratedCount: 5,
      }),
    ).toEqual({ query: "Alpha" });
  });

  test("浏览列表：搜索仍带 browse 条件", () => {
    expect(
      buildBrowseDirectoryFilter({
        query: " beta ",
        showUncompleted: false,
        showLargeUnrated: true,
        maxUnratedCount: 4,
      }),
    ).toEqual({
      query: "beta",
      browse: { showUncompleted: false, showLargeUnrated: true, maxUnratedCount: 4 },
    });
  });

  test("内存位置被复制保存，清理只移除仍使用该游标的记录", () => {
    const store = createDirectoryNavigationStore();
    const selection = { showCompleted: false, showSmallUnrated: true, minUnratedCount: 1 };
    const definition = {
      parentId: "parent",
      filterBy: { selection },
      orderBy: { ...selectionDirectoryOrder },
    };
    store.remember("dir-a", { cursor: "cursor-1", definition });
    selection.minUnratedCount = 99;
    expect(store.get("dir-a")).toEqual({
      cursor: "cursor-1",
      definition: {
        parentId: "parent",
        filterBy: {
          selection: { showCompleted: false, showSmallUnrated: true, minUnratedCount: 1 },
        },
        orderBy: selectionDirectoryOrder,
      },
    });
    store.forget("dir-a", "other-cursor");
    expect(store.get("dir-a")).toBeDefined();
    store.forget("dir-a", "cursor-1");
    expect(store.get("dir-a")).toBeUndefined();
  });

  test("每个存储实例独立保存位置，不共享进程级状态", () => {
    const first = createDirectoryNavigationStore();
    const second = createDirectoryNavigationStore();
    first.remember("dir-a", {
      cursor: "cursor-1",
      definition: {
        parentId: "parent",
        filterBy: { query: "x" },
        orderBy: selectionDirectoryOrder,
      },
    });

    expect(first.get("dir-a")?.cursor).toBe("cursor-1");
    expect(second.get("dir-a")).toBeUndefined();
  });

  test("遥测摘要只记录导航定义，不暴露节点内部结构", () => {
    const summary = describeDirectoryNavigationDefinition({
      parentId: "parent",
      filterBy: { query: "x" },
      orderBy: browseDirectoryOrder,
    });
    expect(summary.filter).toBe(JSON.stringify({ query: "x" }));
    expect(summary.orderBy).toContain("PROGRESSIVE_LATEST_IMAGE_TIME");
    expect(summary.orderBy).toContain("DESC");
  });
});

function navigationPage(
  edges: { id: string; cursor: string }[],
  options: { hasNextPage?: boolean; endCursor?: string | null } = {},
) {
  return {
    data: {
      node: {
        __typename: "Directory",
        id: "parent",
        directoriesV2: {
          __typename: "DirectoryConnection",
          edges: edges.map((edge) => ({
            __typename: "DirectoryEdge",
            cursor: edge.cursor,
            node: {
              __typename: "Directory",
              id: edge.id,
              parentId: "parent",
              relPath: `p/${edge.id}`,
              root: false,
              lastSession: null,
              state: null,
            },
          })),
          pageInfo: {
            __typename: "PageInfo",
            hasNextPage: options.hasNextPage ?? false,
            hasPreviousPage: false,
            startCursor: edges[0]?.cursor ?? null,
            endCursor: options.endCursor ?? edges.at(-1)?.cursor ?? null,
          },
        },
      },
    },
  };
}

const DEFINITION = {
  parentId: "parent",
  filterBy: { selection: { showCompleted: false, showSmallUnrated: false, minUnratedCount: 1 } },
  orderBy: { ...selectionDirectoryOrder },
};

function callVariables(index: number): Record<string, unknown> {
  const options = mocks.queryMock.mock.calls[index]?.[1] as
    | { variables?: Record<string, unknown> }
    | undefined;
  if (!options?.variables) throw new Error(`第 ${index} 次查询没有变量`);
  return options.variables;
}

describe("在目录导航中定位目录位置", () => {
  test("不带游标创建导航，用 endCursor 沿同一导航翻页直到找到目录", async () => {
    mocks.queryMock
      .mockResolvedValueOnce(
        navigationPage([{ id: "dir-a", cursor: "cursor-a" }], {
          hasNextPage: true,
          endCursor: "cursor-a",
        }),
      )
      .mockResolvedValueOnce(
        navigationPage([
          { id: "dir-b", cursor: "cursor-b" },
          { id: "dir-c", cursor: "cursor-c" },
        ]),
      );

    await expect(findDirectoryNavigationPosition("dir-c", DEFINITION)).resolves.toEqual({
      cursor: "cursor-c",
      definition: DEFINITION,
    });

    expect(mocks.queryMock).toHaveBeenCalledTimes(2);
    expect(callVariables(0)).toEqual({
      id: "parent",
      filterBy: DEFINITION.filterBy,
      orderBy: DEFINITION.orderBy,
      first: 100,
    });
    expect(callVariables(0)).not.toHaveProperty("after");
    expect(callVariables(0)).not.toHaveProperty("before");
    expect(callVariables(1)).toMatchObject({ after: "cursor-a", first: 100 });
    expect(callVariables(1)).not.toHaveProperty("before");
  });

  test("找到目录后立即停止，不请求后续页", async () => {
    mocks.queryMock.mockResolvedValueOnce(
      navigationPage([{ id: "dir-c", cursor: "cursor-c" }], {
        hasNextPage: true,
        endCursor: "cursor-c",
      }),
    );

    await expect(findDirectoryNavigationPosition("dir-c", DEFINITION)).resolves.toMatchObject({
      cursor: "cursor-c",
    });
    expect(mocks.queryMock).toHaveBeenCalledTimes(1);
  });

  test("导航走完仍未找到时返回 undefined", async () => {
    mocks.queryMock.mockResolvedValueOnce(navigationPage([{ id: "dir-a", cursor: "cursor-a" }]));

    await expect(findDirectoryNavigationPosition("dir-c", DEFINITION)).resolves.toBeUndefined();
    expect(mocks.queryMock).toHaveBeenCalledTimes(1);
  });

  test("服务端声称还有下一页却缺少 endCursor 时直接报错", async () => {
    mocks.queryMock.mockResolvedValueOnce(
      navigationPage([], { hasNextPage: true, endCursor: null }),
    );

    await expect(findDirectoryNavigationPosition("dir-c", DEFINITION)).rejects.toThrow(
      "目录导航缺少继续分页所需的 endCursor",
    );
  });

  test("请求下一页时 endCursor 未推进直接报错，不重复请求同一页", async () => {
    mocks.queryMock
      .mockResolvedValueOnce(
        navigationPage([{ id: "dir-a", cursor: "cursor-a" }], {
          hasNextPage: true,
          endCursor: "cursor-a",
        }),
      )
      .mockResolvedValueOnce(
        navigationPage([{ id: "dir-b", cursor: "cursor-b" }], {
          hasNextPage: true,
          endCursor: "cursor-a",
        }),
      );

    await expect(findDirectoryNavigationPosition("dir-c", DEFINITION)).rejects.toThrow(
      "目录导航分页未推进：endCursor 未变化",
    );
    expect(mocks.queryMock).toHaveBeenCalledTimes(2);
  });

  test("服务端声称还有下一页却返回空页时直接报错", async () => {
    mocks.queryMock
      .mockResolvedValueOnce(
        navigationPage([{ id: "dir-a", cursor: "cursor-a" }], {
          hasNextPage: true,
          endCursor: "cursor-a",
        }),
      )
      .mockResolvedValueOnce(navigationPage([], { hasNextPage: true, endCursor: "cursor-b" }));

    await expect(findDirectoryNavigationPosition("dir-c", DEFINITION)).rejects.toThrow(
      "目录导航分页未推进：返回空页",
    );
  });

  test("查询失败时错误上抛而不是当作未找到", async () => {
    const failure = new Error("导航查询失败");
    mocks.queryMock.mockRejectedValueOnce(failure);

    await expect(findDirectoryNavigationPosition("dir-c", DEFINITION)).rejects.toBe(failure);
  });
});
