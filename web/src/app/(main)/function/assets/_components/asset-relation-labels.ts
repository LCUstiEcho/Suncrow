import { planeText } from "./asset-plane-i18n";

const RELATION_KIND_LABELS: Record<string, { zh: string; en: string }> = {
  acl_grant: { zh: "ACL 授权", en: "ACL grant" },
  member_of: { zh: "属于成员", en: "Member of" },
  synced_from: { zh: "同步自", en: "Synced from" },
  candidate_synced_from: { zh: "候选同步自", en: "Candidate synced from" },
  corresponds_to: { zh: "对应关系", en: "Corresponds to" },
  trusts: { zh: "域信任", en: "Trusts" },
  federates_with: { zh: "联合配置", en: "Federates with" },
  domain_config: { zh: "域配置", en: "Domain config" },
  contains: { zh: "包含", en: "Contains" },
  contains_host: { zh: "包含主机", en: "Contains host" },
  contains_identity: { zh: "包含身份", en: "Contains identity" },
  contains_endpoint: { zh: "包含接口", en: "Contains endpoint" },
  exposes_service: { zh: "暴露服务", en: "Exposes service" },
  hosts_app: { zh: "承载应用", en: "Hosts app" },
  serves_app: { zh: "为应用提供服务", en: "Serves app" },
  has_domain_controller: { zh: "域控制器", en: "Domain controller" },
  has_local_identity: { zh: "本机身份", en: "Local identity" },
  owns: { zh: "拥有", en: "Owns" },
  has_permission: { zh: "权限授予", en: "Has permission" },
};

/** Localized label for a known relation kind; unknown kinds display verbatim. */
export function relationKindLabel(kind: string): string {
  const entry = RELATION_KIND_LABELS[kind];
  return entry ? planeText(entry.zh, entry.en) : kind;
}

const RELATION_STATE_LABELS: Record<string, { zh: string; en: string }> = {
  observed: { zh: "已观测", en: "Observed" },
  inferred: { zh: "推断", en: "Inferred" },
  candidate: { zh: "候选", en: "Candidate" },
};

/** Localized label for a relation state; unknown states display verbatim. */
export function relationStateLabel(state: string): string {
  const entry = RELATION_STATE_LABELS[state];
  return entry ? planeText(entry.zh, entry.en) : state;
}

export const RELATION_STATE_TONE: Record<string, string> = {
  observed: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
  inferred: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400",
  candidate: "border-violet-500/30 bg-violet-500/10 text-violet-700 dark:text-violet-400",
};
