-- Operators can mark a custom Agent as workflow-only: it stays editable and
-- triggerable on the Agents page, but it is hidden from the chat assistant
-- picker and POST /api/conversations refuses manual conversations with it.
-- Built-in roles keep their code-owned rule (only role='assistant' is chattable).
ALTER TABLE agents ADD COLUMN IF NOT EXISTS chat_selectable BOOLEAN NOT NULL DEFAULT true;
