import { hmac } from "@noble/hashes/hmac.js";
import { sha256 } from "@noble/hashes/sha2.js";
import { markerAt } from "./scrubMarker";

// #region 脱敏契约
/** 导航现场字段：不透明游标、筛选定义（可能含搜索词）与排序摘要，统一替换为伪标识 */
const CURSOR_FIELDS = new Set(["cursor", "filter", "orderBy"]);

/** 服务端签名器定义的图片访问 URL 前缀 */
const IMAGE_URL_PREFIX = "/image/";

/** 相对路径逐段转义后的字形：URL 路径字符与 %XX 转义，不含空白与 ? */
const IMAGE_PATH_GLYPHS = /^[A-Za-z0-9\-._~$&+:=@%/]+$/;

export interface ScrubbableEvent {
  message?: string;
  request?: { url?: string };
  exception?: {
    values?: {
      type?: string;
      value?: string;
      stacktrace?: {
        frames?: {
          filename?: string;
          abs_path?: string;
          function?: string;
          module?: string;
          context_line?: string;
          pre_context?: string[];
          post_context?: string[];
          lineno?: number;
        }[];
      };
    }[];
  };
  extra?: Record<string, unknown>;
  tags?: Record<string, unknown>;
  contexts?: Record<string, unknown>;
  breadcrumbs?: { message?: string; data?: Record<string, unknown> }[];
}
// #endregion

/** 每个事件独立随机盐：同事件内可互相比较，不同事件之间不可关联 */
export function newSalt(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

/** 用盐做 HMAC-SHA256，只取前 8 字节，保留足够区分度又便于阅读 */
export function pseudonymize(value: string, salt: string): string {
  const digest = hmac(sha256, new TextEncoder().encode(salt), new TextEncoder().encode(value));
  return Array.from(digest.slice(0, 8), (byte) => byte.toString(16).padStart(2, "0")).join("");
}

/** 已知敏感字段按业务规则保留前缀并换成伪标识 */
export function scrubId(value: string, salt: string, prefix: string): string {
  return prefix + pseudonymize(value, salt);
}

// #region 字符串脱敏扫描
interface ImageURLFragment {
  /** 相对路径起点，其前的 /image/ 前缀与签名段逐字保留 */
  relStart: number;
  /** 转义后的相对路径字形，作为伪标识输入 */
  relPath: string;
  /** 查询串起点，从此处继续扫描 */
  queryStart: number;
}

/**
 * 从 index 处识别图片 URL：/image/<sig>/<relPath>?<params>。
 * 签名段不含 / 与 ?；相对路径逐段转义，因此首个字面 ? 即查询串起点。
 */
function imageURLAt(value: string, index: number): ImageURLFragment | undefined {
  if (!value.startsWith(IMAGE_URL_PREFIX, index)) return undefined;
  const sigStart = index + IMAGE_URL_PREFIX.length;
  const sigEnd = value.indexOf("/", sigStart);
  if (sigEnd < 0 || sigEnd === sigStart) return undefined;
  if (value.slice(sigStart, sigEnd).includes("?")) return undefined;
  const relStart = sigEnd + 1;
  const queryStart = value.indexOf("?", relStart);
  if (queryStart < 0 || queryStart === relStart) return undefined;
  const relPath = value.slice(relStart, queryStart);
  // 转义后的路径不会跨越空白等普通文本，避免把后续无关文本的 ? 误当查询起点
  if (!IMAGE_PATH_GLYPHS.test(relPath)) return undefined;
  return { relStart, relPath, queryStart };
}

/**
 * 单趟扫描字符串：标记区间与图片 URL 的相对路径各自整体替换，插入的伪标识不再被另一规则改写；
 * 其余字符（含 URL 前缀、签名、查询串、栈帧与数值）逐字保留。
 */
function scrubString(value: string, salt: string): string {
  const repl = (data: string) => `!${pseudonymize(data, salt)}`;
  let result = "";
  let index = 0;
  while (index < value.length) {
    // 标记优先：标记内部即使含有 URL 字形也整体脱敏，不再按 URL 规则二次切分
    const marker = markerAt(value, index);
    if (marker) {
      result += repl(marker.data);
      index = marker.end;
      continue;
    }
    const image = imageURLAt(value, index);
    if (image) {
      result += value.slice(index, image.relStart) + repl(image.relPath);
      // 查询串逐字保留，从 ? 继续扫描，后续片段仍按各自规则处理
      index = image.queryStart;
      continue;
    }
    result += value[index];
    index += 1;
  }
  return result;
}
// #endregion

function scrubRecord(data: Record<string, unknown>, salt: string): Record<string, unknown> {
  const result: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(data)) {
    if (key === "scrubSalt") {
      result[key] = value;
    } else if (key === "cursor" && value && typeof value === "object" && !Array.isArray(value)) {
      const cursor: Record<string, unknown> = {};
      for (const [cursorKey, cursorValue] of Object.entries(value)) {
        if (typeof cursorValue !== "string") {
          cursor[cursorKey] = cursorValue;
        } else {
          cursor[cursorKey] = CURSOR_FIELDS.has(cursorKey)
            ? scrubId(cursorValue, salt, "cursor:")
            : scrubString(cursorValue, salt);
        }
      }
      result[key] = cursor;
    } else if (typeof value === "string") {
      result[key] = scrubString(value, salt);
    } else if (Array.isArray(value)) {
      result[key] = value.map((item) =>
        typeof item === "string"
          ? scrubString(item, salt)
          : item && typeof item === "object"
            ? scrubRecord(item as Record<string, unknown>, salt)
            : item,
      );
    } else if (value && typeof value === "object") {
      result[key] = scrubRecord(value as Record<string, unknown>, salt);
    } else {
      result[key] = value;
    }
  }
  return result;
}

function scrubOptionalString(value: string | undefined, salt: string): string | undefined {
  return value === undefined ? undefined : scrubString(value, salt);
}

function scrubStringList(values: string[] | undefined, salt: string): string[] | undefined {
  return values?.map((value) => scrubString(value, salt));
}

/**
 * 发送前统一脱敏：服务端定义的标记区间与图片 URL 的相对路径段用同一盐替换为 !<hash>，
 * 盐写进 extra 供有本地目录的用户还原；图片 URL 的路由前缀、签名与查询串以及其余一切内容原样保留。
 */
export function scrubEvent<T extends ScrubbableEvent>(event: T, salt: string): T {
  return {
    ...event,
    message: scrubOptionalString(event.message, salt),
    request: event.request?.url
      ? { ...event.request, url: scrubString(event.request.url, salt) }
      : event.request,
    exception: event.exception
      ? {
          ...event.exception,
          values: event.exception.values?.map((value) => ({
            ...value,
            type: scrubOptionalString(value.type, salt),
            value: scrubOptionalString(value.value, salt),
            stacktrace: value.stacktrace
              ? {
                  ...value.stacktrace,
                  frames: value.stacktrace.frames?.map((frame) => ({
                    ...frame,
                    filename: scrubOptionalString(frame.filename, salt),
                    abs_path: scrubOptionalString(frame.abs_path, salt),
                    function: scrubOptionalString(frame.function, salt),
                    module: scrubOptionalString(frame.module, salt),
                    context_line: scrubOptionalString(frame.context_line, salt),
                    pre_context: scrubStringList(frame.pre_context, salt),
                    post_context: scrubStringList(frame.post_context, salt),
                  })),
                }
              : value.stacktrace,
          })),
        }
      : event.exception,
    extra: { ...event.extra, ...scrubRecord(event.extra ?? {}, salt), scrubSalt: salt },
    tags: event.tags ? scrubRecord(event.tags, salt) : event.tags,
    contexts: event.contexts ? scrubRecord(event.contexts, salt) : event.contexts,
    breadcrumbs: event.breadcrumbs?.map((breadcrumb) => ({
      ...breadcrumb,
      message: scrubOptionalString(breadcrumb.message, salt),
      data: breadcrumb.data ? scrubRecord(breadcrumb.data, salt) : breadcrumb.data,
    })),
  };
}
