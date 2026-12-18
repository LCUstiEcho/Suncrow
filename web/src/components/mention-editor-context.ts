"use client";

import * as React from "react";

export type MentionEditorUiState = {
  invalidIds: Set<string>;
  disabled: boolean;
  remove: (nodeKey: string) => void;
};

export const MentionEditorContext = React.createContext<MentionEditorUiState>({
  invalidIds: new Set(),
  disabled: false,
  remove: () => undefined,
});
