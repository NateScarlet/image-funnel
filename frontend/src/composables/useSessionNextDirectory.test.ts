import { beforeEach, describe, expect, test, vi } from "vitest";
import { effectScope, ref } from "vue";
import { flushPromises } from "@vue/test-utils";
import type { BrowseDirectoriesQueryVariables, DirectoryFragment, SessionFragment } from "@/graphql/generated";
import type { DirectoryOrderBy } from "@/graphql/generated";
import type { NavigationEvent } from "@/utils/telemetry";

const mocks = vi.hoisted(() => ({
  queryMock: vi.fn(),
}));

vi.mock("@/graphql/utils/query", () => ({ default: mocks.queryMock }));

import useSessionNextDirectory from "./useSessionNextDirectory";
import {
  clearDirectoryNavigationPositions,
  getDirectoryNavigationPosition,
  rememberDirectoryNavigation,
  type DirectoryNavigationDefinition,
} from "@/utils/directoryNavigation";

const SELECTION_ORDER = {
  field: "PROGRESSIVE_LATEST_IMAGE_TIME",
  direction: "ASC",
} as DirectoryOrderBy;

function makeDir(id: string, parentId = "parent-id"): DirectoryFragment {
  return {
    __typename: "Directory",
    id,
    parentId,
    relPath: `p/${id}`,
    root: false,
    lastSession: null,
    state: null,
  };
}

function makeSessionDirectory(id: string): SessionFragment["directory"] {
  return makeDir(id) as unknown as SessionFragment["directory"];
}

function makeEdge(id: string, cursor: string) {
  return { __typename: "DirectoryEdge" as const, cursor, node: makeDir(id) };
}

function queryResult(edges: ReturnType<typeof makeEdge>[]) {
  return {
    data: {
      node: {
        __typename: "Directory",
        id: "parent-id",
        directoriesV2: {
          __typename: "DirectoryConnection",
          edges,
          nodes: edges.map((edge) => edge.node),
          pageInfo: {
            __typename: "PageInfo",
            hasNextPage: false,
            hasPreviousPage: false,
            startCursor: null,
            endCursor: null,
          },
        },
      },
    },
  };
}

const SELECTION_FILTER = {
  selection: { showCompleted: false, showSmallUnrated: false, minUnratedCount: 1 },
};

const DEFINITION: DirectoryNavigationDefinition = {
  parentId: "parent-id",
  filterBy: SELECTION_FILTER,
  orderBy: SELECTION_ORDER,
};

function decisionCalls() {
  return mocks.queryMock.mock.calls.filter(
    (call) => !(call[1] as { context?: { suppressError?: boolean } } | undefined)?.context?.suppressError,
  );
}

function setup(sessionId: string, directoryId: string) {
  const currentDirectory = ref<SessionFragment["directory"] | undefined>(
    makeSessionDirectory(directoryId),
  );
  const events: NavigationEvent[] = [];
  const scope = effectScope();
  let result!: ReturnType<typeof useSessionNextDirectory>;
  scope.run(() => {
    result = useSessionNextDirectory(() => sessionId, currentDirectory, (event) => events.push(event));
  });
  return { result, currentDirectory, events, scope };
}

beforeEach(() => {
  vi.clearAllMocks();
  clearDirectoryNavigationPositions();
  mocks.queryMock.mockResolvedValue(queryResult([]));
});

describe("useSessionNextDirectory 内存导航上下文", () => {
  test("没有内存上下文时不查询、不猜测后继", async () => {
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    expect(result.nextDirectoryId.value).toBeUndefined();
    await expect(result.resolveNextDirectory()).resolves.toBeUndefined();
    expect(mocks.queryMock).not.toHaveBeenCalled();
    expect(result.navigationContext()).toMatchObject({ decisionBranch: "no-context" });
  });

  test("提交后用同一游标与同一 filter/orderBy 查询 after+first:1 取后继", async () => {
    rememberDirectoryNavigation("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    mocks.queryMock.mockResolvedValue(queryResult([makeEdge("dir-d", "cursor-d")]));
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    expect(result.nextDirectoryId.value).toBe("dir-d");
    await expect(result.resolveNextDirectory()).resolves.toBe("dir-d");

    const calls = decisionCalls();
    expect(calls).toHaveLength(1);
    const options = calls[0]?.[1] as { variables: BrowseDirectoriesQueryVariables };
    expect(options.variables).toEqual({
      id: "parent-id",
      filterBy: SELECTION_FILTER,
      orderBy: SELECTION_ORDER,
      after: "cursor-c",
      first: 1,
    });
    expect(options.variables).not.toHaveProperty("before");
    expect(options.variables).not.toHaveProperty("last");
  });

  test("解析后继不提前推进当前游标，确认提交成功后才把后继边设为新当前项", async () => {
    rememberDirectoryNavigation("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    mocks.queryMock.mockResolvedValue(queryResult([makeEdge("dir-d", "cursor-d")]));
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    await expect(result.resolveNextDirectory()).resolves.toBe("dir-d");
    // 尚未确认创建成功：当前上下文保持原游标，后继目录尚未成为当前项
    expect(getDirectoryNavigationPosition("dir-c")?.cursor).toBe("cursor-c");
    expect(getDirectoryNavigationPosition("dir-d")).toBeUndefined();

    result.commitNextDirectory("dir-d");
    expect(getDirectoryNavigationPosition("dir-d")).toEqual({
      cursor: "cursor-d",
      definition: {
        parentId: "parent-id",
        filterBy: SELECTION_FILTER,
        orderBy: SELECTION_ORDER,
      },
    });
  });

  test("创建失败时保留原游标，不提前推进上下文", async () => {
    rememberDirectoryNavigation("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    mocks.queryMock.mockResolvedValue(queryResult([makeEdge("dir-d", "cursor-d")]));
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    await expect(result.resolveNextDirectory()).resolves.toBe("dir-d");
    // 创建会话失败：不调用 commitNextDirectory
    expect(getDirectoryNavigationPosition("dir-c")?.cursor).toBe("cursor-c");
    expect(getDirectoryNavigationPosition("dir-d")).toBeUndefined();
  });

  test("后继为空时返回无后继且保留上下文", async () => {
    rememberDirectoryNavigation("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    await expect(result.resolveNextDirectory()).resolves.toBeUndefined();
    expect(getDirectoryNavigationPosition("dir-c")?.cursor).toBe("cursor-c");
    expect(result.navigationContext().decisionBranch).toBe("exhausted");
  });

  test("失效游标错误清理对应上下文并向上抛出，不伪装成无后继", async () => {
    rememberDirectoryNavigation("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    const failure = new Error("cursor expired");
    mocks.queryMock.mockRejectedValue(failure);
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      const { result } = setup("session-c", "dir-c");
      await flushPromises();

      await expect(result.resolveNextDirectory()).rejects.toBe(failure);
      expect(getDirectoryNavigationPosition("dir-c")).toBeUndefined();
      expect(result.nextDirectoryId.value).toBeUndefined();
    } finally {
      consoleError.mockRestore();
    }
  });

  test("不匹配的 commit 直接失败，不写入错误位置", () => {
    rememberDirectoryNavigation("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    const { result } = setup("session-c", "dir-c");

    expect(() => result.commitNextDirectory("dir-other")).toThrow("无法确认下一个目录的导航位置");
    expect(getDirectoryNavigationPosition("dir-other")).toBeUndefined();
  });
});
