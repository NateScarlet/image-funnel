import { inject, provide, type InjectionKey } from "vue";
import {
  createDirectoryNavigationStore,
  type DirectoryNavigationStore,
} from "@/utils/directoryNavigation";

export const directoryNavigationStoreKey: InjectionKey<DirectoryNavigationStore> = Symbol(
  "directoryNavigationStore",
);

/** 在最外层组件创建并注入目录导航位置存储，使各视图共享同一份页面内存状态 */
export function provideDirectoryNavigationStore(): DirectoryNavigationStore {
  const store = createDirectoryNavigationStore();
  provide(directoryNavigationStoreKey, store);
  return store;
}

/** 获取已注入的目录导航位置存储；缺失时直接失败，不退回隐式全局实例 */
export function useDirectoryNavigationStore(): DirectoryNavigationStore {
  const store = inject(directoryNavigationStoreKey);
  if (!store) throw new Error("目录导航位置存储尚未注入");
  return store;
}
