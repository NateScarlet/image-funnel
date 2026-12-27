import { Kind } from "graphql";
import type { DocumentNode, FragmentDefinitionNode, SelectionSetNode } from "graphql";
import { describe, expect, test } from "vitest";
import * as generated from "./generated";

const operationDocuments = Object.entries(generated)
  .filter(([name]) => name.endsWith("Document"))
  .map(([name, value]) => [name, value as DocumentNode] as const);

function fieldsInSameSelection(
  selectionSet: SelectionSetNode,
  fragments: ReadonlyMap<string, FragmentDefinitionNode>,
  seenFragments: ReadonlySet<string> = new Set(),
): ReadonlySet<string> {
  const names = new Set<string>();

  for (const selection of selectionSet.selections) {
    if (selection.kind === Kind.FIELD) {
      names.add(selection.name.value);
    } else if (selection.kind === Kind.INLINE_FRAGMENT) {
      for (const name of fieldsInSameSelection(selection.selectionSet, fragments, seenFragments)) {
        names.add(name);
      }
    } else if (!seenFragments.has(selection.name.value)) {
      const fragment = fragments.get(selection.name.value);
      if (!fragment) {
        throw new Error(`Fragment "${selection.name.value}" is not defined in operation document`);
      }
      for (const name of fieldsInSameSelection(
        fragment.selectionSet,
        fragments,
        new Set([...seenFragments, selection.name.value]),
      )) {
        names.add(name);
      }
    }
  }

  return names;
}

function findDualConnectionSelections(document: DocumentNode): string[] {
  const fragments = new Map(
    document.definitions
      .filter(
        (definition): definition is FragmentDefinitionNode =>
          definition.kind === Kind.FRAGMENT_DEFINITION,
      )
      .map((definition) => [definition.name.value, definition]),
  );
  const conflicts = new Set<string>();

  function visit(selectionSet: SelectionSetNode, path: string[]) {
    const names = fieldsInSameSelection(selectionSet, fragments);
    if (names.has("edges") && names.has("nodes")) {
      conflicts.add(path.join(" > "));
    }

    for (const selection of selectionSet.selections) {
      if (selection.kind === Kind.FIELD && selection.selectionSet) {
        visit(selection.selectionSet, [...path, selection.name.value]);
      } else if (selection.kind === Kind.INLINE_FRAGMENT && selection.selectionSet) {
        visit(selection.selectionSet, path);
      }
    }
  }

  for (const definition of document.definitions) {
    if (definition.kind === Kind.OPERATION_DEFINITION) {
      visit(definition.selectionSet, [definition.name?.value ?? "<anonymous>"]);
    } else if (definition.kind === Kind.FRAGMENT_DEFINITION) {
      visit(definition.selectionSet, [definition.name.value]);
    }
  }

  return [...conflicts];
}

describe("frontend connection selections", () => {
  test.each(operationDocuments)("%s should not request both edges and nodes", (_name, document) => {
    expect(findDualConnectionSelections(document)).toEqual([]);
  });
});
