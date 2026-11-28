/**
 * 应用级「需脱敏」标记线格式：!<三位数字><数据><反向数字>。
 * 与后端 internal/shared/scrubmarker 共用同一格式；标记只标识脱敏区间，不编码业务语义。
 */
const DIGIT_COUNT = 3;
const DIGIT_CHOICES = 1000;

/** 用 FNV-1a 对数据的 UTF-8 字节做幂等派生，与脱敏盐无关 */
function baseDigits(data: string): number {
  const bytes = new TextEncoder().encode(data);
  let hash = 2166136261 >>> 0;
  for (const byte of bytes) {
    hash = Math.imul(hash ^ byte, 16777619) >>> 0;
  }
  return hash % DIGIT_CHOICES;
}

function digitsOf(value: number): string {
  return String(value % DIGIT_CHOICES).padStart(DIGIT_COUNT, "0");
}

function reverseDigits(digits: string): string {
  return digits.split("").toReversed().join("");
}

function isDigits(value: string): boolean {
  return value.length === DIGIT_COUNT && /^\d+$/.test(value);
}

/** 包装服务端定义的数据；数字只由数据派生，冲突时直接使用派生标记，由扫描器在首次闭合处截断 */
export function wrap(data: string): string {
  const digits = digitsOf(baseDigits(data));
  return `!${digits}${data}${reverseDigits(digits)}`;
}

/** 解包单个完整标记；ID 往返需要还原全部数据，因此按末尾闭合序列解包 */
export function unwrap(value: string): string | undefined {
  if (value.length < 2 * DIGIT_COUNT + 1 || value[0] !== "!" || !isDigits(value.slice(1, 4))) {
    return undefined;
  }
  const closing = reverseDigits(value.slice(1, 4));
  if (!value.endsWith(closing)) return undefined;
  return value.slice(4, value.length - DIGIT_COUNT);
}

/**
 * 从 index 处读取一个完整标记区间。返回数据与区间后的位置；
 * 调用者可借此与其它字符串规则在同一趟扫描中按位置交替处理。
 */
export function markerAt(value: string, index: number): { data: string; end: number } | undefined {
  if (
    value[index] !== "!" ||
    index + 4 > value.length ||
    !isDigits(value.slice(index + 1, index + 4))
  ) {
    return undefined;
  }
  const closing = reverseDigits(value.slice(index + 1, index + 4));
  const relative = value.indexOf(closing, index + 4);
  if (relative < 0) return undefined;
  return { data: value.slice(index + 4, relative), end: relative + DIGIT_COUNT };
}

/** 扫描任意字符串，只把标记区间交给 repl 替换，区间外逐字保留 */
export function scan(value: string, repl: (data: string) => string): string {
  let result = "";
  let index = 0;
  while (index < value.length) {
    const marker = markerAt(value, index);
    if (!marker) {
      result += value[index];
      index += 1;
      continue;
    }
    result += repl(marker.data);
    index = marker.end;
  }
  return result;
}
