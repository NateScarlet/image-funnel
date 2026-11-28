// #region Mock Setup
import { describe, test, expect, vi, beforeEach } from "vitest";
import { mount, flushPromises, type VueWrapper } from "@vue/test-utils";
import CreateNoteForm from "./CreateNoteForm.vue";
import { CreateNoteDocument, type NoteFragment } from "@/graphql/generated";
import type mutate from "@/graphql/utils/mutate";

const { mockMutate, mockShowError, mockShowSuccess } = vi.hoisted(() => ({
  mockMutate: vi.fn<typeof mutate>(),
  mockShowError: vi.fn(),
  mockShowSuccess: vi.fn(),
}));

// jsdom 无 IndexedDB：graphql/client 加载期恢复缓存会报错，与本测试无关
vi.mock("idb-keyval", () => ({
  get: vi.fn(async () => undefined),
  set: vi.fn(async () => undefined),
}));

vi.mock("@/graphql/utils/mutate", () => ({ default: mockMutate }));
vi.mock("@/composables/useNotification", () => ({
  default: () => ({
    showError: mockShowError,
    showSuccess: mockShowSuccess,
    showInfo: vi.fn(),
    showWarning: vi.fn(),
  }),
}));
// #endregion

const noteEditorStub = {
  props: ["modelValue"],
  emits: ["update:modelValue"],
  template: `<textarea class="stub-editor" @input="$emit('update:modelValue', $event.target.value)" />`,
};

function makeNote(relPath: string): NoteFragment {
  return {
    __typename: "Note",
    id: `note:${relPath}`,
    relPath,
    content: "",
    rawContent: "",
    hidden: false,
    modTime: "",
  };
}

async function mountForm(props: {
  directoryId: string;
  directoryRelPath: string;
  existingNotes: NoteFragment[];
}) {
  const wrapper = mount(CreateNoteForm, {
    props,
    global: { stubs: { NoteEditor: noteEditorStub } },
  });
  await wrapper.find('input[type="text"]').setValue("README");
  await wrapper.find("textarea.stub-editor").setValue("笔记内容");
  return wrapper;
}

async function clickSave(wrapper: VueWrapper) {
  const saveButton = wrapper.findAll("button").find((button) => button.text() === "保存");
  expect(saveButton).toBeDefined();
  await saveButton?.trigger("click");
  await flushPromises();
}

beforeEach(() => {
  mockMutate.mockReset();
  mockShowError.mockClear();
  mockShowSuccess.mockClear();
  mockMutate.mockResolvedValue({ data: { createNote: { note: null } }, error: undefined });
});

describe("CreateNoteForm 新建笔记同名校验", () => {
  test("子目录下的同名校验基于目录根相对路径，而非目录 ID", async () => {
    const wrapper = await mountForm({
      // ID 解出的路径与真实目录不同：若表单解析 ID，重名就会漏判
      directoryId: "dir:another-place",
      directoryRelPath: "subdir/风景",
      existingNotes: [makeNote("subdir/风景/README.md")],
    });

    await clickSave(wrapper);

    expect(mockShowError).toHaveBeenCalledWith("该目录下已存在同名笔记");
    expect(mockMutate).not.toHaveBeenCalled();
  });

  test("根目录（空根相对路径）下新建的同名校验同样生效", async () => {
    const wrapper = await mountForm({
      directoryId: "dir:anything",
      directoryRelPath: "",
      existingNotes: [makeNote("README.md")],
    });

    await clickSave(wrapper);

    expect(mockShowError).toHaveBeenCalledWith("该目录下已存在同名笔记");
    expect(mockMutate).not.toHaveBeenCalled();
  });

  test("同名比较不区分大小写", async () => {
    const wrapper = await mountForm({
      directoryId: "dir:anything",
      directoryRelPath: "subdir/风景",
      existingNotes: [makeNote("SUBDIR/风景/Readme.MD")],
    });

    await clickSave(wrapper);

    expect(mockShowError).toHaveBeenCalledWith("该目录下已存在同名笔记");
    expect(mockMutate).not.toHaveBeenCalled();
  });

  test("非同名提交把目录 ID 作为不透明字符串原样传给 createNote", async () => {
    const directoryId = "dir:!123风景321";
    const wrapper = await mountForm({
      directoryId,
      directoryRelPath: "subdir/风景",
      existingNotes: [makeNote("other-dir/README.md")],
    });

    await clickSave(wrapper);

    expect(mockShowError).not.toHaveBeenCalled();
    expect(mockMutate).toHaveBeenCalledWith(CreateNoteDocument, {
      variables: {
        input: { directoryId, name: "README", content: "笔记内容" },
      },
    });
    expect(mockShowSuccess).toHaveBeenCalledWith("新建笔记成功");
  });
});
