import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { effectScope, ref, type EffectScope } from "vue";
import { flushPromises } from "@vue/test-utils";
import { CombinedGraphQLErrors, registerLinkError } from "@apollo/client/errors";
import type {
  BrowseDirectoriesQueryVariables,
  DirectoryFragment,
  SessionFragment,
} from "@/graphql/generated";
import type { DirectoryOrderBy } from "@/graphql/generated";
import type { NavigationEvent } from "@/utils/telemetry";

const mocks = vi.hoisted(() => ({
  queryMock: vi.fn(),
}));

vi.mock("@/graphql/utils/query", () => ({ default: mocks.queryMock }));

import useSessionNextDirectory from "./useSessionNextDirectory";
import {
  minUnratedCount,
  showCompletedDirectories,
  showSmallUnrated,
} from "./useDirectorySelectionFilters";
import {
  createDirectoryNavigationStore,
  type DirectoryNavigationDefinition,
  type DirectoryNavigationStore,
} from "@/utils/directoryNavigation";
import { isDirectoryPageWaitCancelled } from "@/utils/directoryPageWaitCancelled";
import useNotification from "./useNotification";

const SELECTION_ORDER = {
  field: "PROGRESSIVE_LATEST_IMAGE_TIME",
  direction: "ASC",
} as DirectoryOrderBy;

function makeDir(id: string, parentId: string | null = "parent-id"): DirectoryFragment {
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

function makeSessionDirectory(
  id: string,
  parentId: string | null = "parent-id",
): SessionFragment["directory"] {
  return makeDir(id, parentId) as unknown as SessionFragment["directory"];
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
    (call) =>
      !(call[1] as { context?: { suppressError?: boolean } } | undefined)?.context?.suppressError,
  );
}

function cursorFailure(code = "DIRECTORY_NAVIGATION_CURSOR_EXPIRED") {
  return new CombinedGraphQLErrors({
    data: null,
    errors: [{ message: "目录导航游标错误", extensions: { code } }],
  });
}

const scopes: EffectScope[] = [];

function setup(sessionId: string, directoryId: string, parentId: string | null = "parent-id") {
  const currentDirectory = ref<SessionFragment["directory"] | undefined>(
    makeSessionDirectory(directoryId, parentId),
  );
  const events: NavigationEvent[] = [];
  const scope = effectScope();
  let result!: ReturnType<typeof useSessionNextDirectory>;
  scope.run(() => {
    result = useSessionNextDirectory(
      () => sessionId,
      currentDirectory,
      (event) => events.push(event),
      directoryNavigation,
    );
  });
  scopes.push(scope);
  return { result, currentDirectory, events, scope };
}

afterEach(() => {
  for (const scope of scopes.splice(0)) scope.stop();
});

let directoryNavigation: DirectoryNavigationStore;

beforeEach(() => {
  vi.clearAllMocks();
  directoryNavigation = createDirectoryNavigationStore();
  useNotification().clear();
  showCompletedDirectories.value = false;
  showSmallUnrated.value = false;
  minUnratedCount.value = 1;
  mocks.queryMock.mockResolvedValue(queryResult([]));
});

describe("useSessionNextDirectory 内存导航上下文", () => {
  test("没有内存位置时在父目录选择导航中定位当前目录，后继沿用这份导航的游标", async () => {
    mocks.queryMock.mockImplementation((_document, options) => {
      const variables = (options as { variables: BrowseDirectoriesQueryVariables }).variables;
      if (variables.first === 1) {
        return Promise.resolve(queryResult([makeEdge("dir-d", "cursor-d")]));
      }
      return Promise.resolve(
        queryResult([makeEdge("dir-x", "cursor-x"), makeEdge("dir-c", "cursor-c")]),
      );
    });
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    expect(directoryNavigation.get("dir-c")).toEqual({
      cursor: "cursor-c",
      definition: {
        parentId: "parent-id",
        filterBy: SELECTION_FILTER,
        orderBy: SELECTION_ORDER,
      },
    });

    const locateOptions = mocks.queryMock.mock.calls[0]?.[1] as {
      variables: BrowseDirectoriesQueryVariables;
      context?: { suppressError?: boolean };
    };
    expect(locateOptions.variables).toEqual({
      id: "parent-id",
      filterBy: SELECTION_FILTER,
      orderBy: SELECTION_ORDER,
      first: 100,
    });
    expect(locateOptions.variables).not.toHaveProperty("after");
    expect(locateOptions.variables).not.toHaveProperty("before");

    expect(result.nextDirectoryId.value).toBe("dir-d");
    await expect(result.resolveNextDirectory()).resolves.toBe("dir-d");
    const decisionOptions = mocks.queryMock.mock.calls.at(-1)?.[1] as {
      variables: BrowseDirectoriesQueryVariables;
    };
    expect(decisionOptions.variables).toMatchObject({ after: "cursor-c", first: 1 });
  });

  test("定位导航定义跟随当前选择筛选开关", async () => {
    showCompletedDirectories.value = true;
    showSmallUnrated.value = true;
    minUnratedCount.value = 4;
    setup("session-c", "dir-c");
    await flushPromises();

    const locateOptions = mocks.queryMock.mock.calls[0]?.[1] as {
      variables: BrowseDirectoriesQueryVariables;
    };
    expect(locateOptions.variables.filterBy).toEqual({
      selection: { showCompleted: true, showSmallUnrated: true, minUnratedCount: 4 },
    });
    expect(locateOptions.variables.orderBy).toEqual(SELECTION_ORDER);
  });

  test("显示已达标目录开关打开时，已完成目录作为主导航后继正常预览并在提交后确认", async () => {
    showCompletedDirectories.value = true;
    mocks.queryMock.mockImplementation((_document, options) => {
      const variables = (options as { variables: BrowseDirectoriesQueryVariables }).variables;
      if (variables.first === 1) {
        return Promise.resolve(queryResult([makeEdge("dir-completed", "cursor-completed")]));
      }
      return Promise.resolve(queryResult([makeEdge("dir-c", "cursor-c")]));
    });
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    expect(result.nextDirectoryId.value).toBe("dir-completed");
    await expect(result.resolveNextDirectory()).resolves.toBe("dir-completed");

    const decisionOptions = mocks.queryMock.mock.calls.at(-1)?.[1] as {
      variables: BrowseDirectoriesQueryVariables;
    };
    expect(decisionOptions.variables).toMatchObject({
      filterBy: {
        selection: { showCompleted: true, showSmallUnrated: false, minUnratedCount: 1 },
      },
      after: "cursor-c",
      first: 1,
    });
    result.commitNextDirectory("dir-completed");
    expect(directoryNavigation.get("dir-completed")).toEqual({
      cursor: "cursor-completed",
      definition: {
        parentId: "parent-id",
        filterBy: {
          selection: { showCompleted: true, showSmallUnrated: false, minUnratedCount: 1 },
        },
        orderBy: SELECTION_ORDER,
      },
    });
  });

  test("定位期间目录已有位置时不覆盖", async () => {
    let resolveLocate!: (value: ReturnType<typeof queryResult>) => void;
    mocks.queryMock.mockImplementationOnce(
      () =>
        new Promise<ReturnType<typeof queryResult>>((resolve) => {
          resolveLocate = resolve;
        }),
    );
    setup("session-c", "dir-c");

    // 定位查询尚未返回时，目录通过其他路径先得到了一份新位置
    directoryNavigation.remember("dir-c", {
      cursor: "newer-cursor",
      definition: {
        parentId: "parent-id",
        filterBy: { query: "updated" },
        orderBy: SELECTION_ORDER,
      },
    });
    resolveLocate(queryResult([makeEdge("dir-c", "located-cursor")]));
    await flushPromises();

    expect(directoryNavigation.get("dir-c")?.cursor).toBe("newer-cursor");
  });

  test("从额外展示项进入的目录不在主导航中，预览与提交都没有后继且不查询额外展示列表", async () => {
    mocks.queryMock.mockResolvedValue(queryResult([makeEdge("dir-main", "cursor-main")]));
    const { result } = setup("session-extra", "dir-extra");
    await flushPromises();

    const locateOptions = mocks.queryMock.mock.calls[0]?.[1] as {
      variables: BrowseDirectoriesQueryVariables;
    };
    expect(locateOptions.variables.filterBy).toEqual(SELECTION_FILTER);
    expect(locateOptions.variables.filterBy).not.toHaveProperty("hasChild");
    expect(directoryNavigation.get("dir-extra")).toBeUndefined();
    expect(result.nextDirectoryId.value).toBeUndefined();
    await expect(result.resolveNextDirectory()).resolves.toBeUndefined();
    expect(result.nextDirectoryId.value).toBeUndefined();
    expect(result.navigationContext()).toMatchObject({ decisionBranch: "no-context" });
    expect(mocks.queryMock).toHaveBeenCalledTimes(1);
  });

  test("等待定位期间当前目录已切换时取消本次决策，不清理旧目录刚记录的位置", async () => {
    let resolveLocate!: (value: ReturnType<typeof queryResult>) => void;
    mocks.queryMock.mockImplementationOnce(
      () =>
        new Promise<ReturnType<typeof queryResult>>((resolve) => {
          resolveLocate = resolve;
        }),
    );
    const { result, currentDirectory } = setup("session-c", "dir-c");
    const decision = result.resolveNextDirectory().then(
      () => {
        throw new Error("应取消旧目录的后继决策");
      },
      (error: unknown) => error,
    );
    currentDirectory.value = makeSessionDirectory("dir-x");
    resolveLocate(queryResult([makeEdge("dir-c", "cursor-c")]));
    await flushPromises();

    const error = await decision;
    expect(isDirectoryPageWaitCancelled(error)).toBe(true);
    expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-c");
    expect(directoryNavigation.get("dir-x")).toBeUndefined();
  });

  test("游标失效清理上下文后，再次决策会重新定位并用新导航解析后继", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    const failure = cursorFailure();
    mocks.queryMock.mockImplementation((_document, options) => {
      const variables = (options as { variables: BrowseDirectoriesQueryVariables }).variables;
      return variables.after === "cursor-c"
        ? Promise.reject(failure)
        : Promise.resolve(queryResult([]));
    });
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      const { result } = setup("session-c", "dir-c");
      await flushPromises();
      await expect(result.resolveNextDirectory()).rejects.toBe(failure);
      expect(directoryNavigation.get("dir-c")).toBeUndefined();

      mocks.queryMock.mockClear();
      mocks.queryMock.mockImplementation((_document, options) => {
        const variables = (options as { variables: BrowseDirectoriesQueryVariables }).variables;
        if (variables.first === 1) {
          return Promise.resolve(queryResult([makeEdge("dir-d", "cursor-d")]));
        }
        return Promise.resolve(queryResult([makeEdge("dir-c", "cursor-new")]));
      });

      await expect(result.resolveNextDirectory()).resolves.toBe("dir-d");
      const options = mocks.queryMock.mock.calls.map(
        (call) => (call[1] as { variables: BrowseDirectoriesQueryVariables }).variables,
      );
      const locateVariables = options.find((variables) => variables.first === 100);
      expect(locateVariables).toMatchObject({
        id: "parent-id",
        filterBy: SELECTION_FILTER,
        orderBy: SELECTION_ORDER,
        first: 100,
      });
      expect(locateVariables).not.toHaveProperty("after");
      expect(
        options.some((variables) => variables.after === "cursor-new" && variables.first === 1),
      ).toBe(true);
      expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-new");
      expect(result.navigationContext().decisionBranch).toBe("resolved");
    } finally {
      consoleError.mockRestore();
    }
  });

  test("链路错误不清理位置，再次决策重试同一游标", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    const failure = new Error("网络请求失败");
    registerLinkError(failure);
    mocks.queryMock.mockImplementation((_document, options) => {
      const variables = (options as { variables: BrowseDirectoriesQueryVariables }).variables;
      return variables.after === "cursor-c"
        ? Promise.reject(failure)
        : Promise.resolve(queryResult([]));
    });
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      const { result } = setup("session-c", "dir-c");
      await flushPromises();
      await expect(result.resolveNextDirectory()).rejects.toBe(failure);
      expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-c");

      mocks.queryMock.mockImplementation((_document, options) => {
        const variables = (options as { variables: BrowseDirectoriesQueryVariables }).variables;
        return variables.after === "cursor-c" && variables.first === 1
          ? Promise.resolve(queryResult([makeEdge("dir-d", "cursor-d")]))
          : Promise.resolve(queryResult([]));
      });
      await expect(result.resolveNextDirectory()).resolves.toBe("dir-d");
      expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-c");
    } finally {
      consoleError.mockRestore();
    }
  });

  test("入场定位失败给出本地错误提示，完成决策时重新定位并用同一导航解析后继", async () => {
    const failure = new Error("定位查询失败");
    mocks.queryMock.mockRejectedValueOnce(failure);
    const { result } = setup("session-c", "dir-c");
    await flushPromises();
    expect(directoryNavigation.get("dir-c")).toBeUndefined();
    expect(useNotification().notifications.value).toContainEqual(
      expect.objectContaining({ type: "error", message: "定位查询失败" }),
    );

    mocks.queryMock.mockImplementation((_document, options) => {
      const variables = (options as { variables: BrowseDirectoriesQueryVariables }).variables;
      if (variables.first === 1) {
        return Promise.resolve(queryResult([makeEdge("dir-d", "cursor-d")]));
      }
      return Promise.resolve(queryResult([makeEdge("dir-c", "cursor-c")]));
    });
    await expect(result.resolveNextDirectory()).resolves.toBe("dir-d");
    expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-c");
  });

  test("根目录没有父目录导航可用时不发起定位查询，完成决策视为无后继", async () => {
    const { result } = setup("session-root", "root-id", null);
    await flushPromises();

    await expect(result.resolveNextDirectory()).resolves.toBeUndefined();
    expect(mocks.queryMock).not.toHaveBeenCalled();
    expect(result.navigationContext()).toMatchObject({ decisionBranch: "no-context" });
  });

  test("提交后用同一游标与同一 filter/orderBy 查询 after+first:1 取后继", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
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
    // 已有导航位置时不再发起定位查询，只保留预览与决策两次后继查询
    expect(mocks.queryMock).toHaveBeenCalledTimes(2);
  });

  test("解析后继不提前推进当前游标，确认提交成功后才把后继边设为新当前项", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    mocks.queryMock.mockResolvedValue(queryResult([makeEdge("dir-d", "cursor-d")]));
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    await expect(result.resolveNextDirectory()).resolves.toBe("dir-d");
    // 尚未确认创建成功：当前上下文保持原游标，后继目录尚未成为当前项
    expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-c");
    expect(directoryNavigation.get("dir-d")).toBeUndefined();

    result.commitNextDirectory("dir-d");
    expect(directoryNavigation.get("dir-d")).toEqual({
      cursor: "cursor-d",
      definition: {
        parentId: "parent-id",
        filterBy: SELECTION_FILTER,
        orderBy: SELECTION_ORDER,
      },
    });
  });

  test("创建失败时保留原游标，不提前推进上下文", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    mocks.queryMock.mockResolvedValue(queryResult([makeEdge("dir-d", "cursor-d")]));
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    await expect(result.resolveNextDirectory()).resolves.toBe("dir-d");
    // 创建会话失败：不调用 commitNextDirectory
    expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-c");
    expect(directoryNavigation.get("dir-d")).toBeUndefined();
  });

  test("后继为空时返回无后继且保留上下文", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    const { result } = setup("session-c", "dir-c");
    await flushPromises();

    await expect(result.resolveNextDirectory()).resolves.toBeUndefined();
    expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-c");
    expect(result.navigationContext().decisionBranch).toBe("exhausted");
  });

  test("失效游标错误清理对应上下文并向上抛出，不伪装成无后继", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    const failure = cursorFailure("DIRECTORY_NAVIGATION_CURSOR_MISMATCH");
    mocks.queryMock.mockRejectedValue(failure);
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      const { result } = setup("session-c", "dir-c");
      await flushPromises();

      await expect(result.resolveNextDirectory()).rejects.toBe(failure);
      expect(directoryNavigation.get("dir-c")).toBeUndefined();
      expect(result.nextDirectoryId.value).toBeUndefined();
    } finally {
      consoleError.mockRestore();
    }
  });

  test("不匹配的 commit 直接失败，不写入错误位置", () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    const { result } = setup("session-c", "dir-c");

    expect(() => result.commitNextDirectory("dir-other")).toThrow("无法确认下一个目录的导航位置");
    expect(directoryNavigation.get("dir-other")).toBeUndefined();
  });
});
