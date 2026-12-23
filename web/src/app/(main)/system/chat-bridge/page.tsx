"use client";

import { PageHeader } from "@/components/page-header";
import { t } from "@/i18n";

import { ChatBotPanel } from "./_components/chat-bot-panel";

export default function ChatBridgePage() {
  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <PageHeader
        title={t("Chat bot")}
        description={t(
          "Talk to Suncrow from Telegram. Only the chats you allow below can use the bot; every other chat gets one refusal and is then ignored.",
        )}
      />
      <ChatBotPanel />
    </div>
  );
}
