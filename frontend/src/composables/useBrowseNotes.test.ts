import { effectScope, nextTick, type EffectScope } from "vue";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { FormattedExecutionResult } from "graphql";
import type { NoteFragment } from "@/graphql/generated";
import useBrowseNotes from "./useBrowseNotes";

// 使用真实 Apollo Client 与项目 composable，仅以 fake link 代替外部 GraphQL 服务端。
const server = vi.hoisted(() => ({
  initialNotes: [] as Array<Record<string, unknown>>,
  subscriptions: new Map<string, Array<(value: FormattedExecutionResult) => void>>(),
}));

vi.mock("@/graphql/client", async () => {
  const { ApolloClient, ApolloLink, InMemoryCache, Observable } =
    await import("@apollo/client/core");

  const link = new ApolloLink((operation) => {
    const operationName = operation.operationName ?? "";

    if (operationName === "BrowseNotes") {
      return new Observable((observer) => {
        queueMicrotask(() => {
          const notes = server.initialNotes;
          observer.next({
            data: {
              __typename: "Query",
              node: {
                __typename: "Directory",
                id: "dir-1",
                notes: {
                  __typename: "NoteConnection",
                  nodes: notes,
                  edges: notes.map((note) => ({
                    __typename: "NoteEdge",
                    cursor: "cursor",
                    node: note,
                  })),
                  pageInfo: {
                    __typename: "PageInfo",
                    hasNextPage: false,
                    hasPreviousPage: false,
                    startCursor: null,
                    endCursor: null,
                  },
                },
              },
            },
          });
          observer.complete();
        });
        return () => {};
      });
    }

    return new Observable<FormattedExecutionResult>((observer) => {
      const listeners = server.subscriptions.get(operationName) ?? [];
      listeners.push((value) => observer.next(value));
      server.subscriptions.set(operationName, listeners);
      return () => {};
    });
  });

  const client = new ApolloClient({
    link,
    cache: new InMemoryCache(),
    assumeImmutableResults: true,
  });
  return { default: client, client };
});

function makeNote(overrides: Partial<NoteFragment> = {}): NoteFragment {
  return {
    __typename: "Note",
    id: "note:note",
    relPath: "note.md",
    content: "initial",
    rawContent: "initial",
    hidden: false,
    modTime: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

function emitNoteSaved(note: NoteFragment) {
  for (const listener of server.subscriptions.get("NoteSaved") ?? []) {
    listener({ data: { __typename: "Subscription", noteSaved: note } });
  }
}

function emitDirEntryDeleted(relPaths: string[]) {
  for (const listener of server.subscriptions.get("DirEntryDeleted") ?? []) {
    listener({
      data: {
        __typename: "Subscription",
        dirEntryDeleted: relPaths.map((relPath) => ({
          __typename: "DirEntryDeleted",
          relPath,
        })),
      },
    });
  }
}

function startNotes(scope: EffectScope) {
  const notes = scope.run(() => useBrowseNotes({ id: "dir-1" }).notes);
  if (!notes) throw new Error("effect scope 未返回笔记列表");
  return notes;
}

async function flushAsync() {
  await Promise.resolve();
  await Promise.resolve();
  await nextTick();
}

describe("useBrowseNotes 保存与删除事件对账", () => {
  beforeEach(() => {
    server.initialNotes = [];
    server.subscriptions.clear();
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  test("已排队的删除在 noteSaved 之后 flush 时不移除最新笔记", async () => {
    server.initialNotes = [makeNote()];
    const scope = effectScope();
    const notes = startNotes(scope);
    await flushAsync();
    await vi.advanceTimersByTimeAsync(0);
    await nextTick();
    expect(notes.value.map((note) => note.id)).toEqual(["note:note"]);

    // 先占用 throttle，使随后的同路径删除进入 trailing 队列。
    emitDirEntryDeleted(["unrelated.tmp"]);
    await flushAsync();
    emitDirEntryDeleted(["note.md"]);
    await flushAsync();
    emitDirEntryDeleted(["note.md"]);
    await flushAsync();
    const saved = makeNote({ content: "latest", rawContent: "latest" });
    emitNoteSaved(saved);
    emitNoteSaved(saved);
    await flushAsync();
    await vi.advanceTimersByTimeAsync(1e3);
    await nextTick();

    expect(notes.value).toHaveLength(1);
    expect(notes.value[0]?.id).toBe("note:note");
    expect(notes.value[0]?.content).toBe("latest");
    scope.stop();
  });

  test("真实删除仍移除笔记且不会被无关 noteSaved 恢复", async () => {
    server.initialNotes = [makeNote()];
    const scope = effectScope();
    const notes = startNotes(scope);
    await flushAsync();
    await vi.advanceTimersByTimeAsync(0);
    await nextTick();
    expect(notes.value.map((note) => note.id)).toEqual(["note:note"]);

    emitDirEntryDeleted(["note.md"]);
    await flushAsync();
    emitDirEntryDeleted(["note.md"]);
    await flushAsync();
    await vi.advanceTimersByTimeAsync(1e3);
    await nextTick();
    expect(notes.value).toEqual([]);

    emitNoteSaved(makeNote({ id: "note:other", relPath: "other.md", content: "changed" }));
    await flushAsync();
    expect(notes.value.map((note) => note.id)).toEqual(["note:other"]);
    expect(notes.value[0]?.content).toBe("changed");
    scope.stop();
  });

  test("非笔记路径、重复删除和重复保存不影响目标笔记", async () => {
    server.initialNotes = [makeNote()];
    const scope = effectScope();
    const notes = startNotes(scope);
    await flushAsync();
    await vi.advanceTimersByTimeAsync(0);
    await nextTick();

    emitDirEntryDeleted(["note.md~", "note.md.tmp", ".tmp", "other.md"]);
    emitDirEntryDeleted(["note.md~", "other.tmp"]);
    emitNoteSaved(makeNote({ id: "note:other", relPath: "other.md" }));
    await flushAsync();
    await vi.advanceTimersByTimeAsync(1e3);
    await nextTick();

    // 无关 noteSaved 可以正常新增其他笔记，但不影响目标笔记临时文件过滤。
    expect(notes.value.map((note) => note.relPath)).not.toContain("note.md~");
    expect(notes.value.map((note) => note.relPath)).not.toContain("note.md.tmp");
    expect(notes.value.map((note) => note.relPath)).not.toContain(".tmp");
    expect(notes.value.filter((note) => note.id === "note:note")).toHaveLength(1);

    // 目标笔记自身的重复保存幂等，最新内容胜出。
    const saved = makeNote({ content: "latest", rawContent: "latest" });
    emitNoteSaved(saved);
    emitNoteSaved(saved);
    await flushAsync();
    expect(notes.value.filter((note) => note.id === "note:note")).toHaveLength(1);
    expect(notes.value.find((note) => note.id === "note:note")?.content).toBe("latest");
    scope.stop();
  });
});
