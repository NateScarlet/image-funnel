import { beforeEach, describe, expect, test, vi } from "vitest";
import { effectScope, nextTick, ref, type Ref } from "vue";
import { flushPromises } from "@vue/test-utils";
import type { DirectoryFragment, DirectoryOrderBy, SessionFragment } from "@/graphql/generated";
import type { NavigationEvent } from "@/utils/telemetry";

const mocks = vi.hoisted(() => ({ queryMock: vi.fn() }));
vi.mock("@/graphql/utils/query", () => ({ default: mocks.queryMock }));

import useSessionNextDirectory from "./useSessionNextDirectory";
import {
  createDirectoryNavigationStore,
  type DirectoryNavigationDefinition,
  type DirectoryNavigationStore,
} from "@/utils/directoryNavigation";

let directoryNavigation: DirectoryNavigationStore;

const ORDER: DirectoryOrderBy = {
  field: "PROGRESSIVE_LATEST_IMAGE_TIME",
  direction: "ASC",
} as DirectoryOrderBy;

const DEFINITION: DirectoryNavigationDefinition = {
  parentId: "parent-id",
  filterBy: { selection: { showCompleted: false, showSmallUnrated: false, minUnratedCount: 1 } },
  orderBy: ORDER,
};

function makeDir(id: string): DirectoryFragment {
  return {
    __typename: "Directory",
    id,
    parentId: "parent-id",
    relPath: `p/${id}`,
    root: false,
    lastSession: null,
    state: null,
  };
}

function makeEdge(id: string, cursor: string) {
  return { __typename: "DirectoryEdge" as const, cursor, node: makeDir(id) };
}

function resultWith(edges: ReturnType<typeof makeEdge>[]) {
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

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}

function setup(sessionId: Ref<string>, directoryId: string) {
  const currentDirectory = ref<SessionFragment["directory"] | undefined>(
    makeDir(directoryId) as unknown as SessionFragment["directory"],
  );
  const events: NavigationEvent[] = [];
  const scope = effectScope();
  let result!: ReturnType<typeof useSessionNextDirectory>;
  scope.run(() => {
    result = useSessionNextDirectory(
      sessionId,
      currentDirectory,
      (event) => events.push(event),
      directoryNavigation,
    );
  });
  return { result, currentDirectory, events };
}

beforeEach(() => {
  vi.clearAllMocks();
  directoryNavigation = createDirectoryNavigationStore();
  mocks.queryMock.mockResolvedValue(resultWith([]));
});

describe("useSessionNextDirectory 预览", () => {
  test("预览只查询当前上下文的后继边，不修改已保存的游标", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    mocks.queryMock.mockResolvedValue(resultWith([makeEdge("dir-d", "cursor-d")]));
    const { result } = setup(ref("session-c"), "dir-c");
    await flushPromises();

    expect(result.nextDirectoryId.value).toBe("dir-d");
    expect(mocks.queryMock).toHaveBeenCalledTimes(1);
    const options = mocks.queryMock.mock.calls[0]?.[1] as {
      variables: Record<string, unknown>;
      context?: { suppressError?: boolean };
    };
    expect(options.variables).toMatchObject({ id: "parent-id", after: "cursor-c", first: 1 });
    expect(options.context).toEqual({ suppressError: true });
    expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-c");
  });

  test("决策期间冻结预览且不泄漏到切换后的会话", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    mocks.queryMock.mockResolvedValue(resultWith([makeEdge("dir-d", "cursor-d")]));
    const sessionId = ref("session-c");
    const { result, currentDirectory } = setup(sessionId, "dir-c");
    await flushPromises();
    expect(result.nextDirectoryId.value).toBe("dir-d");

    const decision = deferred<ReturnType<typeof resultWith>>();
    mocks.queryMock.mockImplementationOnce(() => decision.promise);
    const pending = result.resolveNextDirectory();
    await nextTick();
    expect(result.nextDirectoryId.value).toBe("dir-d");

    // 路由切到新会话：上一会话冻结的预览对新会话不可见
    sessionId.value = "session-next";
    currentDirectory.value = makeDir("dir-e") as unknown as SessionFragment["directory"];
    await nextTick();
    expect(result.nextDirectoryId.value).toBeUndefined();

    decision.resolve(resultWith([makeEdge("dir-f", "cursor-f")]));
    await expect(pending).resolves.toBe("dir-f");
    expect(result.nextDirectoryId.value).toBeUndefined();
  });

  test("预览查询失败不清空上下文，也不伪装成没有后继的决策", async () => {
    directoryNavigation.remember("dir-c", { cursor: "cursor-c", definition: DEFINITION });
    mocks.queryMock.mockRejectedValue(new Error("stale cursor"));
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      const { result } = setup(ref("session-c"), "dir-c");
      await flushPromises();
      expect(result.nextDirectoryId.value).toBeUndefined();
      expect(directoryNavigation.get("dir-c")?.cursor).toBe("cursor-c");
    } finally {
      consoleError.mockRestore();
    }
  });
});
