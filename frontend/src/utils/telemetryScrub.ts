import { hmac } from "@noble/hashes/hmac.js";
import { sha256 } from "@noble/hashes/sha2.js";
import { scan } from "./scrubMarker";

// #region 脱敏契约
/** 游标字段编码排序键或用户搜索词，按业务规则脱敏（用户自由输入不适用标记约定） */
const CURSOR_FIELDS = new Set(["after", "sortKey", "query"]);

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

/** 只替换服务端定义的标记区间；标记外的栈帧、URL 路径与数值逐字保留 */
function scrubString(value: string, salt: string): string {
  return scan(value, (data) => `!${pseudonymize(data, salt)}`);
}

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
 * 发送前统一脱敏：服务端定义的标记区间用同一盐替换为 !<hash>，盐写进 extra 供有本地目录的用户还原；
 * 其余一切内容原样保留，不清空面包屑。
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
