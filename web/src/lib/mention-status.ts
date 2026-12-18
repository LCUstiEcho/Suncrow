import type { MessageMentionStatus } from "@/lib/types";

export const MENTION_STATUS_BATCH_SIZE = 200;

type Pending = {
  promise: Promise<MessageMentionStatus | null>;
  resolve: (value: MessageMentionStatus | null) => void;
  reject: (reason: unknown) => void;
};

/**
 * Coalesces current-status lookups across every mounted transcript/side panel.
 * Concurrent requests for the same message share one promise, and each network
 * call contains at most 200 UUIDs.
 */
export class MentionStatusBatcher {
  private readonly pending = new Map<string, Pending>();
  private readonly fetcher: (messageUids: string[]) => Promise<MessageMentionStatus[]>;
  private readonly debounceMs: number;
  private timer: ReturnType<typeof setTimeout> | null = null;
  private disposed = false;

  constructor(fetcher: (messageUids: string[]) => Promise<MessageMentionStatus[]>, debounceMs = 30) {
    this.fetcher = fetcher;
    this.debounceMs = debounceMs;
  }

  request(messageUid: string): Promise<MessageMentionStatus | null> {
    const uid = messageUid.trim();
    if (!uid || this.disposed) return Promise.resolve(null);
    const existing = this.pending.get(uid);
    if (existing) return existing.promise;
    let resolve!: (value: MessageMentionStatus | null) => void;
    let reject!: (reason: unknown) => void;
    const promise = new Promise<MessageMentionStatus | null>((res, rej) => {
      resolve = res;
      reject = rej;
    });
    this.pending.set(uid, { promise, resolve, reject });
    if (this.timer === null) {
      this.timer = setTimeout(() => {
        this.timer = null;
        void this.flush();
      }, this.debounceMs);
    }
    return promise;
  }

  async flush(): Promise<void> {
    if (this.timer !== null) {
      clearTimeout(this.timer);
      this.timer = null;
    }
    if (this.disposed || this.pending.size === 0) return;
    const snapshot = [...this.pending.entries()];
    this.pending.clear();
    const chunks: [string, Pending][][] = [];
    for (let index = 0; index < snapshot.length; index += MENTION_STATUS_BATCH_SIZE) {
      chunks.push(snapshot.slice(index, index + MENTION_STATUS_BATCH_SIZE));
    }
    await Promise.all(
      chunks.map(async (chunk) => {
        try {
          const items = await this.fetcher(chunk.map(([uid]) => uid));
          const byUID = new Map(items.map((item) => [item.message_uid, item]));
          for (const [uid, waiter] of chunk) waiter.resolve(byUID.get(uid) ?? null);
        } catch (error) {
          for (const [, waiter] of chunk) waiter.reject(error);
        }
      }),
    );
    if (!this.disposed && this.pending.size > 0 && this.timer === null) {
      this.timer = setTimeout(() => {
        this.timer = null;
        void this.flush();
      }, this.debounceMs);
    }
  }

  dispose() {
    this.disposed = true;
    if (this.timer !== null) {
      clearTimeout(this.timer);
      this.timer = null;
    }
    for (const waiter of this.pending.values()) waiter.resolve(null);
    this.pending.clear();
  }
}
