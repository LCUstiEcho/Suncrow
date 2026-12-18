import { type AgentFilterOption, resolveDraftAgentKey } from "@/lib/chat-agent-filter";
import { draftFromPlainText, emptyMentionDraft, newClientMessageId, normalizeMentionDraft } from "@/lib/chat-mentions";
import {
  createRequests,
  isRequestAction,
  type RequestAction,
  type Requests,
  requestReducer,
} from "@/lib/reducers/request";
import { setSlice } from "@/lib/reducers/slice";
import type { MentionDraft } from "@/lib/types";

export type DraftChatRequest = "send" | "upload";

export type DraftChatForm = {
  agentKey: string;
  /** null = the default LLM profile. */
  llmProfileId: number | null;
  draft: MentionDraft;
  clientMessageId: string;
  /** Stable across conversation creation and upload retries for this unsent chat. */
  draftId: string;
};

export type DraftChatState = {
  form: DraftChatForm;
  /**
   * `send` creates the conversation and sends the first message; `upload` creates it
   * and uploads the picked files. Both stay pending on success, because the parent
   * switches to the new conversation; only a failure finishes them.
   */
  requests: Requests<DraftChatRequest>;
};

export type DraftChatAction =
  | RequestAction<DraftChatRequest>
  | { type: "agentChanged"; agentKey: string }
  /** The agent list or the sidebar filter changed: keep, default or fall back the picked agent. */
  | {
      type: "agentDefaultsChanged";
      agents: readonly AgentFilterOption[];
      defaultAgentKey: string | null;
      filterChanged: boolean;
    }
  | { type: "llmProfileChanged"; llmProfileId: number | null }
  | { type: "draftChanged"; draft: MentionDraft; clientMessageId?: string }
  | { type: "inputChanged"; input: string };

export const initialDraftChatState: DraftChatState = {
  form: {
    agentKey: "",
    llmProfileId: null,
    draft: emptyMentionDraft(),
    clientMessageId: newClientMessageId(),
    draftId: newClientMessageId("draft"),
  },
  requests: createRequests<DraftChatRequest>(["send", "upload"]),
};

export function initDraftChatState(): DraftChatState {
  return {
    form: {
      agentKey: "",
      llmProfileId: null,
      draft: emptyMentionDraft(),
      clientMessageId: newClientMessageId(),
      draftId: newClientMessageId("draft"),
    },
    requests: createRequests<DraftChatRequest>(["send", "upload"]),
  };
}

function patchForm(state: DraftChatState, patch: Partial<DraftChatForm>): DraftChatState {
  const form = { ...state.form, ...patch };
  return (Object.keys(patch) as (keyof DraftChatForm)[]).every((k) => form[k] === state.form[k])
    ? state
    : { ...state, form };
}

export function draftChatReducer(state: DraftChatState, action: DraftChatAction): DraftChatState {
  if (isRequestAction<DraftChatRequest>(action)) {
    return setSlice(state, "requests", requestReducer(state.requests, action));
  }
  switch (action.type) {
    case "agentChanged":
      return patchForm(state, { agentKey: action.agentKey });
    case "agentDefaultsChanged":
      return patchForm(state, {
        agentKey: resolveDraftAgentKey(
          state.form.agentKey,
          action.agents,
          action.defaultAgentKey,
          action.filterChanged,
        ),
      });
    case "llmProfileChanged":
      return patchForm(state, { llmProfileId: action.llmProfileId });
    case "draftChanged":
      return patchForm(state, {
        draft: normalizeMentionDraft(action.draft),
        clientMessageId: action.clientMessageId ?? newClientMessageId(),
      });
    case "inputChanged":
      return patchForm(state, {
        draft: draftFromPlainText(action.input),
        clientMessageId: newClientMessageId(),
      });
  }
}
