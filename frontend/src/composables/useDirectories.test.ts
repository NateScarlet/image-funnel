import { beforeEach, describe, expect, test, vi } from "vitest";
import { computed, ref, type Ref } from "vue";
import useDirectories from "./useDirectories";
import { DirectoryOrderField, OrderDirection, type BrowseDirectoriesQueryVariables, type DirectoryFragment } from "@/graphql/generated";
import { DirectoryPageWaitCancelledError } from "@/utils/directoryPageWaitCancelled";

const mocks = vi.hoisted(() => ({
  browseMock: vi.fn(),
  edges: undefined as unknown as Ref<Array<{ cursor: string; node: DirectoryFragment }>>,
  hasNextPage: undefined as unknown as Ref<boolean>,
  fetchMore: vi.fn(),
}));

vi.mock("./domain/useDirectoryBrowse", () => ({
  default: (variables: unknown, options?: unknown) => mocks.browseMock(variables, options),
}));

vi.mock("./useStorage", () => ({ default: () => ({ model: ref(undefined), flush: vi.fn() }) }));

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

function setup() {
  mocks.browseMock.mockReturnValue({
    currentDirectory: computed(() => undefined),
    directories: computed(() => mocks.edges.value.map(({ node, cursor }) => ({ dir: node, cursor }))),
    edges: mocks.edges,
    pageInfo: computed(() => ({
      __typename: "PageInfo",
      hasNextPage: mocks.hasNextPage.value,
      hasPreviousPage: false,
      startCursor: null,
      endCursor: "page-end",
    })),
    hasNextPage: mocks.hasNextPage,
    hasPreviousPage: computed(() => false),
    fetchMore: mocks.fetchMore,
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  mocks.edges = ref([
    { cursor: "cursor-b", node: makeDir("b") },
    { cursor: "cursor-a", node: makeDir("a") },
  ]);
  mocks.hasNextPage = ref(true);
  setup();
});

describe("useDirectories 服务端目录导航数据源", () => {
  test("直接按服务端边顺序暴露目录与各自游标，不做本地排序", () => {
    const { directories } = useDirectories(() => ({ id: "parent-id" }));

    expect(directories.value.map((entry) => entry.dir.id)).toEqual(["b", "a"]);
    expect(directories.value.map((entry) => entry.cursor)).toEqual(["cursor-b", "cursor-a"]);
  });

  test("查询变量与 loadingCount 透传给目录连接", () => {
    const variables = computed((): BrowseDirectoriesQueryVariables => ({
      id: "parent-id",
      filterBy: { browse: { showUncompleted: true, showLargeUnrated: false, maxUnratedCount: 3 } },
      orderBy: { field: DirectoryOrderField.PROGRESSIVE_LATEST_IMAGE_TIME, direction: OrderDirection.DESC },
    }));
    const loadingCount = ref(0);

    useDirectories(variables, { loadingCount });

    expect(mocks.browseMock).toHaveBeenCalledWith(variables, { loadingCount });
  });

  test("分页取消按正常结束处理，其余错误继续上抛", async () => {
    const { fetchMore } = useDirectories(() => ({ id: "parent-id" }));
    mocks.fetchMore.mockRejectedValueOnce(new DirectoryPageWaitCancelledError("cancelled"));
    await expect(fetchMore()).resolves.toBeUndefined();

    const failure = new Error("nav cursor expired");
    mocks.fetchMore.mockRejectedValueOnce(failure);
    await expect(fetchMore()).rejects.toBe(failure);
  });
});
