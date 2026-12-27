import { beforeEach, describe, expect, test, vi } from "vitest";
import { DirectoryOrderField, OrderDirection } from "@/graphql/generated";
import {
  browseDirectoryOrder,
  buildBrowseDirectoryFilter,
  buildSelectionDirectoryFilter,
  clearDirectoryNavigationPositions,
  describeDirectoryNavigationDefinition,
  forgetDirectoryNavigation,
  getDirectoryNavigationPosition,
  rememberDirectoryNavigation,
  selectionDirectoryOrder,
} from "./directoryNavigation";

vi.mock("@/graphql/utils/query", () => ({ default: vi.fn() }));

beforeEach(() => {
  clearDirectoryNavigationPositions();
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
    const selection = { showCompleted: false, showSmallUnrated: true, minUnratedCount: 1 };
    const definition = {
      parentId: "parent",
      filterBy: { selection },
      orderBy: { ...selectionDirectoryOrder },
    };
    rememberDirectoryNavigation("dir-a", { cursor: "cursor-1", definition });
    selection.minUnratedCount = 99;
    expect(getDirectoryNavigationPosition("dir-a")).toEqual({
      cursor: "cursor-1",
      definition: {
        parentId: "parent",
        filterBy: { selection: { showCompleted: false, showSmallUnrated: true, minUnratedCount: 1 } },
        orderBy: selectionDirectoryOrder,
      },
    });
    forgetDirectoryNavigation("dir-a", "other-cursor");
    expect(getDirectoryNavigationPosition("dir-a")).toBeDefined();
    forgetDirectoryNavigation("dir-a", "cursor-1");
    expect(getDirectoryNavigationPosition("dir-a")).toBeUndefined();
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
