"use client";

import { t } from "@/i18n";

import { ChatBotPanel } from "./_components/chat-bot-panel";

export default function ChatBridgePage() {
  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div>
        <h1 className="font-semibold text-xl tracking-tight">{t("Chat bot")}</h1>
        <p className="text-muted-foreground text-sm">
          {t(
            "Talk to Suncrow from Telegram. Only the chats you allow below can use the bot; every other chat gets one refusal and is then ignored.",
          )}
        </p>
      </div>
      <ChatBotPanel />
    </div>
  );
}
