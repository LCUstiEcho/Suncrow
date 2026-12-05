import type { LLMProfile } from "@/lib/types";

import type { ProfileFormat } from "../_state/profile-sheet.reducer";

export type ProviderGroup = "vendor" | "relay" | "local";

/**
 * One entry of the built-in provider catalog. Everything here is UI-only:
 * picking a preset fills the existing profile form and stores the resulting
 * format, base URL and model like a manually configured profile would.
 */
export interface ProviderPreset {
  id: string;
  /** Brand name, shown as-is in every locale. */
  name: string;
  /** Extra search terms that are not part of the display name. */
  aliases?: string;
  group: ProviderGroup;
  format: ProfileFormat;
  baseUrl: string;
  /** File name under /icons/providers, without the extension. */
  icon?: string;
  /** The SVG paints with currentColor and must be rendered as a mask. */
  mono?: boolean;
  keyHint?: string;
  keysUrl?: string;
}

export const PROVIDER_PRESETS: ProviderPreset[] = [
  {
    id: "deepseek",
    name: "DeepSeek",
    group: "vendor",
    format: "openai",
    baseUrl: "https://api.deepseek.com/v1",
    icon: "deepseek-color",
    keyHint: "sk-…",
    keysUrl: "https://platform.deepseek.com/api_keys",
  },
  {
    id: "kimi",
    name: "Kimi",
    group: "vendor",
    format: "openai",
    baseUrl: "https://api.moonshot.cn/v1",
    icon: "kimi",
    mono: true,
    keyHint: "sk-…",
    keysUrl: "https://platform.moonshot.cn/console/api-keys",
  },
  {
    id: "zhipu",
    name: "Zhipu GLM",
    group: "vendor",
    format: "openai",
    baseUrl: "https://open.bigmodel.cn/api/paas/v4",
    icon: "zhipu-color",
    keysUrl: "https://open.bigmodel.cn/usercenter/proj-mgmt/apikeys",
  },
  {
    id: "qwen",
    name: "Qwen",
    group: "vendor",
    format: "openai",
    baseUrl: "https://dashscope.aliyuncs.com/compatible-mode/v1",
    icon: "qwen-color",
    keyHint: "sk-…",
    keysUrl: "https://bailian.console.aliyun.com/",
  },
  {
    id: "volcengine",
    name: "Volcengine",
    aliases: "Ark Doubao",
    group: "vendor",
    format: "openai",
    baseUrl: "https://ark.cn-beijing.volces.com/api/v3",
    icon: "volcengine-color",
    keysUrl: "https://console.volcengine.com/ark/region:ark+cn-beijing/apiKey",
  },
  {
    id: "minimax",
    name: "MiniMax",
    group: "vendor",
    format: "openai",
    baseUrl: "https://api.minimaxi.com/v1",
    icon: "minimax-color",
    keysUrl: "https://platform.minimaxi.com/user-center/basic-information/interface-key",
  },
  {
    id: "stepfun",
    name: "StepFun",
    group: "vendor",
    format: "openai",
    baseUrl: "https://api.stepfun.com/v1",
    icon: "stepfun-color",
    keysUrl: "https://platform.stepfun.com/interface-key",
  },
  {
    id: "openai",
    name: "OpenAI",
    group: "vendor",
    format: "openai",
    baseUrl: "https://api.openai.com/v1",
    icon: "openai",
    mono: true,
    keyHint: "sk-…",
    keysUrl: "https://platform.openai.com/api-keys",
  },
  {
    id: "anthropic",
    name: "Anthropic",
    group: "vendor",
    format: "anthropic",
    baseUrl: "https://api.anthropic.com",
    icon: "claude-color",
    keyHint: "sk-ant-…",
    keysUrl: "https://console.anthropic.com/settings/keys",
  },
  {
    id: "google",
    name: "Gemini",
    aliases: "Google",
    group: "vendor",
    format: "openai",
    baseUrl: "https://generativelanguage.googleapis.com/v1beta/openai",
    icon: "gemini-color",
    keyHint: "AIza…",
    keysUrl: "https://aistudio.google.com/apikey",
  },
  {
    id: "xai",
    name: "xAI",
    group: "vendor",
    format: "openai",
    baseUrl: "https://api.x.ai/v1",
    icon: "xai",
    mono: true,
    keyHint: "xai-…",
    keysUrl: "https://console.x.ai",
  },
  {
    id: "mistral",
    name: "Mistral",
    group: "vendor",
    format: "openai",
    baseUrl: "https://api.mistral.ai/v1",
    icon: "mistral-color",
    keysUrl: "https://console.mistral.ai/api-keys",
  },
  {
    id: "groq",
    name: "Groq",
    group: "vendor",
    format: "openai",
    baseUrl: "https://api.groq.com/openai/v1",
    icon: "groq",
    mono: true,
    keyHint: "gsk_…",
    keysUrl: "https://console.groq.com/keys",
  },
  {
    id: "openrouter",
    name: "OpenRouter",
    group: "relay",
    format: "openai",
    baseUrl: "https://openrouter.ai/api/v1",
    icon: "openrouter",
    mono: true,
    keyHint: "sk-or-…",
    keysUrl: "https://openrouter.ai/settings/keys",
  },
  {
    id: "siliconflow",
    name: "SiliconFlow",
    group: "relay",
    format: "openai",
    baseUrl: "https://api.siliconflow.cn/v1",
    icon: "siliconcloud-color",
    keyHint: "sk-…",
    keysUrl: "https://cloud.siliconflow.cn/account/ak",
  },
  {
    id: "modelscope",
    name: "ModelScope",
    group: "relay",
    format: "openai",
    baseUrl: "https://api-inference.modelscope.cn/v1",
    icon: "modelscope-color",
    keysUrl: "https://modelscope.cn/my/myaccesstoken",
  },
  {
    id: "qianfan",
    name: "Qianfan",
    aliases: "Baidu",
    group: "relay",
    format: "openai",
    baseUrl: "https://qianfan.baidubce.com/v2",
    icon: "baiducloud-color",
    keysUrl: "https://console.bce.baidu.com/iam/#/iam/apikey/list",
  },
  {
    id: "together",
    name: "Together AI",
    group: "relay",
    format: "openai",
    baseUrl: "https://api.together.xyz/v1",
    icon: "together-color",
    keysUrl: "https://api.together.ai/settings/api-keys",
  },
  {
    id: "fireworks",
    name: "Fireworks",
    group: "relay",
    format: "openai",
    baseUrl: "https://api.fireworks.ai/inference/v1",
    icon: "fireworks-color",
    keyHint: "fw_…",
    keysUrl: "https://app.fireworks.ai/settings/users/api-keys",
  },
  {
    id: "nvidia",
    name: "NVIDIA",
    aliases: "NIM",
    group: "relay",
    format: "openai",
    baseUrl: "https://integrate.api.nvidia.com/v1",
    icon: "nvidia-color",
    keyHint: "nvapi-…",
    keysUrl: "https://build.nvidia.com/settings/api-keys",
  },
  {
    id: "azure",
    name: "Azure OpenAI",
    group: "vendor",
    format: "openai",
    baseUrl: "",
    icon: "azure-color",
    keyHint: "Azure resource key",
    keysUrl: "https://portal.azure.com",
  },
  {
    id: "bedrock",
    name: "Bedrock",
    aliases: "Amazon AWS",
    group: "vendor",
    format: "bedrock-gateway",
    baseUrl: "",
    icon: "bedrock-color",
    keysUrl: "https://console.aws.amazon.com/bedrock",
  },
  {
    id: "ollama",
    name: "Ollama",
    group: "local",
    format: "ollama",
    baseUrl: "http://127.0.0.1:11434/v1",
    icon: "ollama",
    mono: true,
  },
  {
    id: "vllm",
    name: "vLLM",
    group: "local",
    format: "openai",
    baseUrl: "http://127.0.0.1:8000/v1",
    icon: "vllm-color",
  },
  {
    id: "lmstudio",
    name: "LM Studio",
    group: "local",
    format: "openai",
    baseUrl: "http://127.0.0.1:1234/v1",
    icon: "lmstudio",
    mono: true,
  },
];

export function presetIconSrc(preset: ProviderPreset): string | null {
  return preset.icon ? `/icons/providers/${preset.icon}.svg` : null;
}

function hostOf(raw: string): string {
  try {
    return new URL(raw).hostname.toLowerCase();
  } catch {
    return "";
  }
}

/**
 * Finds the catalog entry a saved profile came from. Profiles store only the
 * resolved endpoint, so the match is by host, then by full base URL for
 * presets that share a host (or have none).
 */
export function presetForProfile(profile: Pick<LLMProfile, "base_url">): ProviderPreset | undefined {
  const base = (profile.base_url ?? "").trim().replace(/\/+$/, "");
  if (!base) return undefined;
  const host = hostOf(base);
  const exact = PROVIDER_PRESETS.find((p) => p.baseUrl && p.baseUrl.replace(/\/+$/, "") === base);
  if (exact) return exact;
  return PROVIDER_PRESETS.find((p) => p.baseUrl && hostOf(p.baseUrl) === host);
}
