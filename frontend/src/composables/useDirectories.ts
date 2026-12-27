import { type MaybeRefOrGetter, type Ref } from "vue";
import useDirectoryBrowse from "./domain/useDirectoryBrowse";
import useStorage from "@/composables/useStorage";
import type { BrowseDirectoriesQueryVariables } from "@/graphql/generated";
import { isDirectoryPageWaitCancelled } from "@/utils/directoryPageWaitCancelled";

// #region 筛选开关全局响应式状态
export const { model: maxUnratedCount } = useStorage<number>(
  localStorage,
  "max_unrated_count_sub_dir_bf16419b",
  () => 0,
);

export const { model: showLargeUnrated } = useStorage<boolean>(
  localStorage,
  "show_large_unrated_sub_dir_3dfc6a37",
  () => false,
);

export const { model: showUncompletedDirectories } = useStorage<boolean>(
  localStorage,
  "show_uncompleted_directories_sub_dir_a72c49b1",
  () => false,
);
// #endregion

/**
 * 目录列表的数据源：直接消费服务端目录导航返回的边顺序与游标，不做本地筛选、统计或排序。
 * 视图通过 variables 显式传入 filterBy 与 orderBy；无 after/before 时创建新导航。
 */
export default function useDirectories(
  variables: MaybeRefOrGetter<BrowseDirectoriesQueryVariables>,
  options?: { loadingCount?: Ref<number> },
) {
  const {
    currentDirectory,
    directories,
    edges,
    pageInfo,
    hasNextPage,
    hasPreviousPage,
    fetchMore: browseFetchMore,
  } = useDirectoryBrowse(variables, { loadingCount: options?.loadingCount });

  /**
   * 列表侧取页：变量切换或作用域销毁导致的取消不是分页失败，
   * 按正常结束处理，避免 UI 滚动回调产生未处理的 Promise 拒绝。
   */
  async function fetchMore(direction?: "forward" | "backward"): Promise<void> {
    try {
      await browseFetchMore(direction);
    } catch (error) {
      if (!isDirectoryPageWaitCancelled(error)) throw error;
    }
  }

  return {
    currentDirectory,
    directories,
    edges,
    pageInfo,
    hasNextPage,
    hasPreviousPage,
    fetchMore,
  };
}
