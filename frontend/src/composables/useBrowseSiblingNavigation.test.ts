import { describe, expect, test, vi, beforeEach } from "vitest";
import { effectScope, nextTick, ref } from "vue";
import { flushPromises } from "@vue/test-utils";
import { CombinedGraphQLErrors } from "@apollo/client/errors";
import useBrowseSiblingNavigation from "./useBrowseSiblingNavigation";
import type { DirectoryConnection, DirectoryEdge } from "@/utils/directoryNavigation";
import type * as DirectoryNavigationModule from "@/utils/directoryNavigation";
import type { DirectoryFilters, DirectoryOrderBy, DirectoryFragment } from "@/graphql/generated";

const mocks = vi.hoisted(() => ({
  queryDirectoryConnection: vi.fn(),
  queryDirectoryEdge: vi.fn(),
}));

vi.mock("@/utils/directoryNavigation", async (importOriginal) => {
  const actual = await importOriginal<typeof DirectoryNavigationModule>();
  return {
    ...actual,
    queryDirectoryConnection: mocks.queryDirectoryConnection,
    queryDirectoryEdge: mocks.queryDirectoryEdge,
  };
});

function makeDir(id: string): DirectoryFragment {
  return {
    __typename: "Directory",
    id,
    parentId: "parent",
    relPath: `parent/${id}`,
    root: false,
    lastSession: null,
    state: null,
  };
}

function makeEdge(id: string, cursor: string): DirectoryEdge {
  return { node: makeDir(id), cursor } as unknown as DirectoryEdge;
}

function makeConnection(edges: DirectoryEdge[], hasNextPage = false): DirectoryConnection {
  return {
    edges,
    pageInfo: {
      hasNextPage,
      hasPreviousPage: false,
      startCursor: edges[0]?.cursor ?? null,
      endCursor: edges.at(-1)?.cursor ?? null,
    },
  } as unknown as DirectoryConnection;
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

const ORDER: DirectoryOrderBy = {
  field: "PROGRESSIVE_LATEST_IMAGE_TIME" as DirectoryOrderBy["field"],
  direction: "DESC" as DirectoryOrderBy["direction"],
};

function setupNavigation(showError: (message: string) => void) {
  const scope = effectScope();
  const navigation = scope.run(() =>
    useBrowseSiblingNavigation({
      parentId: ref<string | undefined>("parent"),
      currentDirectoryId: ref("target"),
      filterBy: ref<DirectoryFilters>({}),
      orderBy: ref<DirectoryOrderBy>(ORDER),
      showError,
    }),
  );
  if (!navigation) throw new Error("composable did not initialize");
  return { navigation, scope };
}

beforeEach(() => {
  vi.clearAllMocks();
  mocks.queryDirectoryEdge.mockResolvedValue(undefined);
});

describe("useBrowseSiblingNavigation", () => {
  test("首个无游标请求完成前快速切换当前目录，新定位会重新发起首屏新导航", async () => {
    const staleFirstPage = deferred<DirectoryConnection>();
    const freshFirstPage = deferred<DirectoryConnection>();
    mocks.queryDirectoryConnection
      .mockImplementationOnce(() => staleFirstPage.promise)
      .mockImplementationOnce(() => freshFirstPage.promise);

    const parentId = ref<string | undefined>("parent");
    const currentDirectoryId = ref("first");
    const filterBy = ref<DirectoryFilters>({});
    const orderBy = ref<DirectoryOrderBy>({
      field: "PROGRESSIVE_LATEST_IMAGE_TIME" as DirectoryOrderBy["field"],
      direction: "DESC" as DirectoryOrderBy["direction"],
    });
    const scope = effectScope();
    const navigation = scope.run(() =>
      useBrowseSiblingNavigation({
        parentId,
        currentDirectoryId,
        filterBy,
        orderBy,
        showError: vi.fn(),
      }),
    );
    if (!navigation) throw new Error("composable did not initialize");

    expect(mocks.queryDirectoryConnection).toHaveBeenCalledTimes(1);
    expect(mocks.queryDirectoryConnection.mock.calls[0][0]).not.toHaveProperty("after");

    currentDirectoryId.value = "second";
    await nextTick();
    expect(mocks.queryDirectoryConnection).toHaveBeenCalledTimes(2);
    expect(mocks.queryDirectoryConnection.mock.calls[1][0]).not.toHaveProperty("after");

    staleFirstPage.resolve(makeConnection([makeEdge("first", "cursor-first")]));
    await flushPromises();
    expect(mocks.queryDirectoryEdge).not.toHaveBeenCalled();

    freshFirstPage.resolve(makeConnection([makeEdge("second", "cursor-second")]));
    await flushPromises();
    await nextTick();
    await flushPromises();

    expect(mocks.queryDirectoryEdge).toHaveBeenCalledWith(
      expect.objectContaining({ before: "cursor-second", last: 1 }),
    );
    expect(mocks.queryDirectoryEdge).toHaveBeenCalledWith(
      expect.objectContaining({ after: "cursor-second", first: 1 }),
    );
    expect(navigation.currentCursor.value).toBe("cursor-second");
    scope.stop();
  });

  test("定位分页缺少 endCursor 时把本地错误交给 showError", async () => {
    const connection = makeConnection([makeEdge("other", "cursor-other")], true);
    connection.pageInfo.endCursor = null;
    mocks.queryDirectoryConnection.mockResolvedValue(connection);
    const showError = vi.fn();
    const { scope } = setupNavigation(showError);

    await flushPromises();
    await nextTick();

    expect(showError).toHaveBeenCalledWith("目录导航缺少继续分页所需的 endCursor");
    scope.stop();
  });

  test("相邻项查询本地失败时提示错误并清理失效状态", async () => {
    mocks.queryDirectoryConnection.mockResolvedValue(
      makeConnection([makeEdge("target", "cursor-target")]),
    );
    mocks.queryDirectoryEdge.mockRejectedValue(new Error("相邻目录查询失败"));
    const showError = vi.fn();
    const { navigation, scope } = setupNavigation(showError);

    await flushPromises();
    await nextTick();

    expect(showError).toHaveBeenCalledWith("相邻目录查询失败");
    expect(navigation.currentCursor.value).toBeUndefined();
    scope.stop();
  });

  test("相邻项 GraphQL 错误交给全局错误链，不在本地重复提示", async () => {
    mocks.queryDirectoryConnection.mockResolvedValue(
      makeConnection([makeEdge("target", "cursor-target")]),
    );
    mocks.queryDirectoryEdge.mockRejectedValue(
      new CombinedGraphQLErrors({
        data: null,
        errors: [{ message: "服务器错误" }],
      }),
    );
    const showError = vi.fn();
    const { scope } = setupNavigation(showError);

    await flushPromises();
    await nextTick();

    expect(showError).not.toHaveBeenCalled();
    scope.stop();
  });
});
