// #region Mock Setup
import { describe, test, expect, vi, beforeEach } from "vitest";
import { mount } from "@vue/test-utils";
import { defineComponent, ref } from "vue";
import NoteList from "./NoteList.vue";

const { mockUseBrowseNotes } = vi.hoisted(() => ({ mockUseBrowseNotes: vi.fn() }));

vi.mock("idb-keyval", () => ({
  get: vi.fn(async () => undefined),
  set: vi.fn(async () => undefined),
}));
vi.mock("@/composables/useBrowseNotes", () => ({ default: mockUseBrowseNotes }));
vi.mock("@/composables/useDirectoryState", () => ({
  useDirectoryState: () => ({ showHiddenNotes: ref(true) }),
}));
vi.mock("@/composables/useInfiniteScroll", () => ({ default: vi.fn() }));
vi.mock("@/composables/useModalDialog", () => ({
  default: () => ({
    component: defineComponent({ template: "<div><slot /></div>" }),
    open: vi.fn(),
    close: vi.fn(),
  }),
}));
// #endregion

const createNoteFormStub = defineComponent({
  props: ["directoryId", "directoryRelPath", "existingNotes"],
  emits: ["close", "saved"],
  template: '<div class="create-note-form-stub" />',
});

beforeEach(() => {
  mockUseBrowseNotes.mockReturnValue({
    notes: ref([]),
    toggleNoteHidden: vi.fn(),
    hasNextPage: ref(false),
    fetchMore: vi.fn(),
  });
});

describe("NoteList 向新建笔记表单传值", () => {
  test("把当前目录的根相对路径与目录 ID 一并传给新建笔记表单", () => {
    const wrapper = mount(NoteList, {
      props: { directoryId: "dir-3", directoryRelPath: "p/dir-3" },
      global: {
        stubs: { CreateNoteForm: createNoteFormStub, NoteForm: true, ToggleSwitch: true },
      },
    });

    const form = wrapper.findComponent(createNoteFormStub);
    expect(form.props("directoryId")).toBe("dir-3");
    expect(form.props("directoryRelPath")).toBe("p/dir-3");
  });
});
