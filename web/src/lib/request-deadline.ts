// A page state must settle even if the network or a proxy ignores abort.
// The controller cancels the underlying request at the deadline, while the
// race releases the awaiting caller if the request never settles.
export function withDeadline<T>(
  load: (signal: AbortSignal) => Promise<T>,
  timeoutMs: number,
  timeoutMessage: string,
): Promise<T> {
  const controller = new AbortController();
  let rejectDeadline: (error: Error) => void = () => undefined;
  const deadline = new Promise<never>((_resolve, reject) => {
    rejectDeadline = reject;
  });
  const timer = setTimeout(() => {
    rejectDeadline(new Error(timeoutMessage));
    controller.abort();
  }, timeoutMs);
  return Promise.race([Promise.resolve().then(() => load(controller.signal)), deadline]).finally(() => {
    clearTimeout(timer);
  });
}
