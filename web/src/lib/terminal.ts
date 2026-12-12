// Terminal output is untrusted text, never HTML. Strip CSI/OSC escapes and C0
// control bytes before rendering it in a <pre>.
// biome-ignore lint/suspicious/noControlCharactersInRegex: sanitizing terminal output necessarily matches control bytes
export function stripTerminalControls(value: string): string {
  return value
    .replace(/\x1b\][^\x07]*(?:\x07|\x1b\\)/g, "")
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "")
    .replace(/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]/g, "");
}
