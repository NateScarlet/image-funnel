import { shallowReactive } from "vue";
import { CombinedGraphQLErrors } from "@apollo/client/errors";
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
  /** 目录名搜索词；省略或空白表示不搜索 */
  query?: string;
  showCompleted: boolean;
  showSmallUnrated: boolean;
  minUnratedCount: number;
}

/**
 * 创建筛选会话列表的目录筛选条件。
 * 搜索时忽略两个展示开关，仅按目录名查询；非搜索时把开关与阈值翻译为 selection 命名条件。
 */
export function buildSelectionDirectoryFilter(
  input: SelectionDirectoryFilterInput,
): DirectoryFilters {
  const queryText = input.query?.trim();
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

const DIRECTORY_NAVIGATION_CURSOR_ERROR_PREFIX = "DIRECTORY_NAVIGATION_CURSOR_";

/** 服务端声明当前导航游标失效、非法或属于其他导航时返回 true */
export function isDirectoryNavigationCursorError(error: unknown): boolean {
  if (!CombinedGraphQLErrors.is(error)) return false;
  return error.errors.some(({ extensions }) => {
    const code = extensions?.code;
    return typeof code === "string" && code.startsWith(DIRECTORY_NAVIGATION_CURSOR_ERROR_PREFIX);
  });
}

/** 目录导航分页每页请求的边数 */
export const DIRECTORY_NAVIGATION_PAGE_SIZE = 100;

/**
 * 读取沿同一目录导航继续向后分页所需的游标。
 * 没有下一页时返回 undefined；服务端声称还有下一页却缺少页尾游标、
 * 返回空页或页尾游标没有推进时直接报错，避免重复请求同一页。
 */
export function readNextDirectoryPageAfter(
  connection: DirectoryConnection | undefined,
  previousAfter: string | undefined,
): string | undefined {
  if (!connection?.pageInfo.hasNextPage) return undefined;
  const endCursor = connection.pageInfo.endCursor;
  if (!endCursor) throw new Error("目录导航缺少继续分页所需的 endCursor");
  if (endCursor === previousAfter) throw new Error("目录导航分页未推进：endCursor 未变化");
  if (connection.edges.length === 0) throw new Error("目录导航分页未推进：返回空页");
  return endCursor;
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

/** 仅保存在页面内存的目录导航位置存储，按目录 ID 索引；由最外层创建并注入 */
export interface DirectoryNavigationStore {
  /** 记录在某个目录导航中选中的目录位置 */
  remember(directoryId: string, position: DirectoryNavigationPosition): void;
  /** 读取目录当前的内存导航位置；没有记录时返回 undefined */
  get(directoryId: string): DirectoryNavigationPosition | undefined;
  /** 仅当记录仍使用指定游标时清理，避免错误清理已经重新选择的新上下文 */
  forget(directoryId: string, cursor: string): void;
}

/** 创建独立的内存导航位置存储；每个应用实例或测试各自持有一份 */
export function createDirectoryNavigationStore(): DirectoryNavigationStore {
  const positions = shallowReactive(new Map<string, DirectoryNavigationPosition>());
  return {
    remember(directoryId, position) {
      positions.set(directoryId, {
        cursor: position.cursor,
        definition: cloneDefinition(position.definition),
      });
    },
    get(directoryId) {
      return positions.get(directoryId);
    },
    forget(directoryId, cursor) {
      const current = positions.get(directoryId);
      if (current?.cursor === cursor) {
        positions.delete(directoryId);
      }
    },
  };
}

/**
 * 在指定导航定义中查找目录的边位置。
 * 首次请求不带游标，由服务端创建一份导航；之后只沿同一导航的 endCursor 向后翻页。
 * 导航中不存在该目录（被筛选条件隐藏）时返回 undefined。
 */
export async function findDirectoryNavigationPosition(
  directoryId: string,
  definition: DirectoryNavigationDefinition,
): Promise<DirectoryNavigationPosition | undefined> {
  let after: string | undefined;
  for (;;) {
    const connection = await queryDirectoryConnection({
      id: definition.parentId,
      filterBy: definition.filterBy,
      orderBy: definition.orderBy,
      first: DIRECTORY_NAVIGATION_PAGE_SIZE,
      ...(after === undefined ? {} : { after }),
    });
    const edge = connection?.edges.find((candidate) => candidate.node.id === directoryId);
    if (edge) {
      return { cursor: edge.cursor, definition: cloneDefinition(definition) };
    }
    after = readNextDirectoryPageAfter(connection, after);
    if (after === undefined) return undefined;
  }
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
