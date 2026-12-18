"use client";

import * as React from "react";

import {
  $getNodeByKey,
  $isTextNode,
  DecoratorNode,
  type EditorConfig,
  type LexicalEditor,
  type LexicalNode,
  type NodeKey,
  type SerializedLexicalNode,
} from "lexical";
import { AtSignIcon, XIcon } from "lucide-react";

import { MentionEditorContext } from "@/components/mention-editor-context";
import { t } from "@/i18n";
import type { MentionDraftDisplay, MentionDraftEntry, SourceRef } from "@/lib/types";
import { cn } from "@/lib/utils";

export type SerializedMentionNode = SerializedLexicalNode & {
  mentionId: string;
  sourceRef: SourceRef;
  selectedHash?: string;
  display?: MentionDraftDisplay;
};

type MentionNodeProps = {
  mentionId: string;
  sourceRef: SourceRef;
  selectedHash?: string;
  display?: MentionDraftDisplay;
};

function MentionDecorator({
  nodeKey,
  mentionId,
  display,
  editor,
}: {
  nodeKey: NodeKey;
  mentionId: string;
  display?: MentionDraftDisplay;
  editor: LexicalEditor;
}) {
  const { invalidIds, disabled, remove } = React.useContext(MentionEditorContext);
  const invalid = invalidIds.has(mentionId);
  const label = display?.label ?? mentionId;
  const kind = display?.kind_label_key ? t(display.kind_label_key) : t("Reference");
  React.useEffect(() => {
    if (!invalid) return;
    const element = editor.getElementByKey(nodeKey);
    element?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [editor, invalid, nodeKey]);
  return (
    <span
      data-mention-id={mentionId}
      data-invalid={invalid ? "true" : undefined}
      className={cn(
        "mx-0.5 inline-flex max-w-[min(20rem,70vw)] items-center gap-1 rounded-md border px-1.5 py-0.5 align-baseline text-xs leading-5",
        invalid
          ? "border-destructive bg-destructive/10 text-destructive"
          : "border-primary/40 bg-primary/10 text-foreground",
        disabled && "opacity-60",
      )}
      title={`${kind}${display?.description ? ` · ${display.description}` : ""}`}
    >
      <AtSignIcon className="size-3 shrink-0 opacity-70" aria-hidden="true" />
      <span className="truncate font-medium">{label}</span>
      <button
        type="button"
        disabled={disabled}
        aria-label={t("Remove reference {label}", { label })}
        className="inline-flex size-4 shrink-0 items-center justify-center rounded-sm opacity-60 hover:bg-foreground/10 hover:opacity-100 focus-visible:ring-1 focus-visible:ring-ring focus-visible:outline-none"
        onMouseDown={(event) => event.preventDefault()}
        onClick={(event) => {
          event.preventDefault();
          event.stopPropagation();
          remove(nodeKey);
        }}
      >
        <XIcon className="size-3" aria-hidden="true" />
      </button>
    </span>
  );
}

export class MentionNode extends DecoratorNode<React.JSX.Element> {
  __mentionId: string;
  __sourceRef: SourceRef;
  __selectedHash?: string;
  __display?: MentionDraftDisplay;

  static getType(): string {
    return "mention";
  }

  static clone(node: MentionNode): MentionNode {
    return new MentionNode(
      {
        mentionId: node.__mentionId,
        sourceRef: { ...node.__sourceRef },
        selectedHash: node.__selectedHash,
        display: node.__display ? { ...node.__display } : undefined,
      },
      node.__key,
    );
  }

  static importJSON(serializedNode: SerializedMentionNode): MentionNode {
    return new MentionNode({
      mentionId: serializedNode.mentionId,
      sourceRef: serializedNode.sourceRef,
      selectedHash: serializedNode.selectedHash,
      display: serializedNode.display,
    });
  }

  constructor(props: MentionNodeProps, key?: NodeKey) {
    super(key);
    this.__mentionId = props.mentionId;
    this.__sourceRef = { ...props.sourceRef };
    this.__selectedHash = props.selectedHash;
    this.__display = props.display ? { ...props.display } : undefined;
  }

  getMentionId(): string {
    return this.getLatest().__mentionId;
  }

  getSourceRef(): SourceRef {
    return { ...this.getLatest().__sourceRef };
  }

  getSelectedHash(): string | undefined {
    return this.getLatest().__selectedHash;
  }

  getDisplay(): MentionDraftDisplay | undefined {
    const display = this.getLatest().__display;
    return display ? { ...display } : undefined;
  }

  toDraftEntry(): MentionDraftEntry {
    const entry: MentionDraftEntry = {
      mention_id: this.getMentionId(),
      source_ref: this.getSourceRef(),
    };
    const selectedHash = this.getSelectedHash();
    const display = this.getDisplay();
    if (selectedHash) entry.selected_hash = selectedHash;
    if (display) entry.display = display;
    return entry;
  }

  createDOM(_config: EditorConfig, _editor: LexicalEditor): HTMLElement {
    const span = document.createElement("span");
    span.className = "inline-flex align-baseline";
    span.contentEditable = "false";
    return span;
  }

  updateDOM(_prevNode: MentionNode, _dom: HTMLElement, _config: EditorConfig): boolean {
    return false;
  }

  decorate(editor: LexicalEditor, _config: EditorConfig): React.JSX.Element {
    return (
      <MentionDecorator nodeKey={this.__key} mentionId={this.__mentionId} display={this.__display} editor={editor} />
    );
  }

  exportJSON(): SerializedMentionNode {
    return {
      ...super.exportJSON(),
      type: "mention",
      version: 1,
      mentionId: this.__mentionId,
      sourceRef: this.__sourceRef,
      selectedHash: this.__selectedHash,
      display: this.__display,
    };
  }
}

export function $createMentionNode(entry: MentionDraftEntry): MentionNode {
  return new MentionNode({
    mentionId: entry.mention_id,
    sourceRef: entry.source_ref,
    selectedHash: entry.selected_hash,
    display: entry.display,
  });
}

export function $isMentionNode(node: LexicalNode | null | undefined): node is MentionNode {
  return node instanceof MentionNode;
}

export function $removeMentionNodeByKey(editor: LexicalEditor, nodeKey: string) {
  editor.update(() => {
    const node = $getNodeByKey(nodeKey);
    if (!$isMentionNode(node)) return;
    let previous = node.getPreviousSibling();
    let next = node.getNextSibling();
    while (previous && !$isTextNode(previous) && previous.getPreviousSibling()) {
      previous = previous.getPreviousSibling();
    }
    while (next && !$isTextNode(next) && next.getNextSibling()) {
      next = next.getNextSibling();
    }
    node.remove();
    if ($isTextNode(next)) next.selectStart();
    else if ($isTextNode(previous)) previous.selectEnd();
  });
  editor.focus();
}
