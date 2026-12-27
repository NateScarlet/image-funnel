import { shallowReactive } from "vue";
import {
  BrowseDirectoriesDocument,
  DirectoryOrderField,
  OrderDirection,
  type BrowseDirectoriesQuery,
  type BrowseDirectoriesQueryVariables,
  type DirectoryBrowseFilter,
  type DirectoryFilters,
  type DirectoryOrderBy,
  type DirectorySelectionFilter,
} from "@/graphql/generated";
import query from "@/graphql/utils/query";

// #region 目录导航排序定义
/** 创建筛选列表（旧到新渐进）使用的目录排序：最新图片时间升序 */
export const selectionDirectoryOrder: DirectoryOrderBy = {
  field: DirectoryOrderField.PROGRESSIVE_LATEST_IMAGE_TIME,
  direction: OrderDirection.ASC,
};

/** 子目录网格与浏览页同级列表（新到旧渐进）使用的目录排序：最新图片时间降序 */
export const browseDirectoryOrder: DirectoryOrderBy = {
  field: DirectoryOrderField.PROGRESSIVE_LATEST_IMAGE_TIME,
  direction: OrderDirection.DESC,
};
// #endregion

// #region 目录筛选构造
export interface SelectionDirectoryFilterInput {
  query: string;
  showCompleted: boolean;
  showSmallUnrated: boolean;
  minUnratedCount: number;
}

/**
 * 创建筛选会话列表的目录筛选条件。
 * 搜索时忽略两个展示开关，仅按目录名查询；非搜索时把开关与阈值翻译为 selection 命名条件。
 */
export function buildSelectionDirectoryFilter(input: SelectionDirectoryFilterInput): DirectoryFilters {
  const queryText = input.query.trim();
  if (queryText) return { query: queryText };

  const selection: DirectorySelectionFilter = {
    showCompleted: input.showCompleted,
    showSmallUnrated: input.showSmallUnrated,
    minUnratedCount: input.minUnratedCount,
  };
  return { selection };
}

export interface BrowseDirectoryFilterInput {
  query: string;
  showUncompleted: boolean;
  showLargeUnrated: boolean;
  maxUnratedCount: number;
}

/**
 * 子目录网格与浏览页同级列表的目录筛选条件。
 * 搜索仍受两个展示开关约束；browse 命名条件由服务端统一判定目录可见性。
 */
export function buildBrowseDirectoryFilter(input: BrowseDirectoryFilterInput): DirectoryFilters {
  const browse: DirectoryBrowseFilter = {
    showUncompleted: input.showUncompleted,
    showLargeUnrated: input.showLargeUnrated,
    maxUnratedCount: input.maxUnratedCount,
  };
  const queryText = input.query.trim();
  return queryText ? { query: queryText, browse } : { browse };
}
// #endregion

// #region 目录连接查询
export type DirectoryConnection = Extract<
  NonNullable<BrowseDirectoriesQuery["node"]>,
  { __typename: "Directory" }
>["directoriesV2"];
export type DirectoryEdge = DirectoryConnection["edges"][number];

/**
 * 直接向服务端请求目录连接。
 * 每次调用都是独立请求：不带 after/before 时创建新导航，带 after/before 时沿用该导航。
 */
export async function queryDirectoryConnection(
  variables: BrowseDirectoriesQueryVariables,
  options?: { suppressError?: boolean },
): Promise<DirectoryConnection | undefined> {
  const result = await query(BrowseDirectoriesDocument, {
    variables,
    fetchPolicy: "no-cache",
    ...(options?.suppressError ? { context: { suppressError: true } } : {}),
  });
  const node = result.data?.node;
  return node?.__typename === "Directory" ? node.directoriesV2 : undefined;
}

/** 查询导航中的单个相邻目录边；没有对应项时返回 undefined */
export async function queryDirectoryEdge(
  variables: BrowseDirectoriesQueryVariables,
  options?: { suppressError?: boolean },
): Promise<DirectoryEdge | undefined> {
  const connection = await queryDirectoryConnection(variables, options);
  return connection?.edges[0];
}
// #endregion

// #region 内存导航上下文
/** 一次目录导航的定义：父目录、筛选条件与排序规则 */
export interface DirectoryNavigationDefinition {
  parentId: string;
  filterBy: DirectoryFilters;
  orderBy: DirectoryOrderBy;
}

/** 目录在导航中的位置：该目录对应边的游标 + 导航定义 */
export interface DirectoryNavigationPosition {
  cursor: string;
  definition: DirectoryNavigationDefinition;
}

function cloneFilterBy(filterBy: DirectoryFilters): DirectoryFilters {
  return {
    ...filterBy,
    ...(filterBy.selection ? { selection: { ...filterBy.selection } } : {}),
    ...(filterBy.browse ? { browse: { ...filterBy.browse } } : {}),
  };
}

function cloneDefinition(definition: DirectoryNavigationDefinition): DirectoryNavigationDefinition {
  return {
    parentId: definition.parentId,
    filterBy: cloneFilterBy(definition.filterBy),
    orderBy: { ...definition.orderBy },
  };
}

/** 仅保存在页面内存的目录导航位置，按目录 ID 索引；刷新页面即全部失效 */
const positions = shallowReactive(new Map<string, DirectoryNavigationPosition>());

/** 记录在某个目录导航中选中的目录位置 */
export function rememberDirectoryNavigation(
  directoryId: string,
  position: DirectoryNavigationPosition,
): void {
  positions.set(directoryId, {
    cursor: position.cursor,
    definition: cloneDefinition(position.definition),
  });
}

/** 读取目录当前的内存导航位置；没有记录时返回 undefined */
export function getDirectoryNavigationPosition(
  directoryId: string,
): DirectoryNavigationPosition | undefined {
  return positions.get(directoryId);
}

/** 仅当记录仍使用指定游标时清理，避免错误清理已经重新选择的新上下文 */
export function forgetDirectoryNavigation(directoryId: string, cursor: string): void {
  const current = positions.get(directoryId);
  if (current?.cursor === cursor) {
    positions.delete(directoryId);
  }
}

/** 清空全部目录导航位置（测试隔离与内存重置用） */
export function clearDirectoryNavigationPositions(): void {
  positions.clear();
}

/** 把导航定义整理为遥测可记录的摘要 */
export function describeDirectoryNavigationDefinition(definition: DirectoryNavigationDefinition): {
  filter: string;
  orderBy: string;
} {
  return {
    filter: JSON.stringify(definition.filterBy),
    orderBy: `${definition.orderBy.field} ${definition.orderBy.direction}`,
  };
}
// #endregion
