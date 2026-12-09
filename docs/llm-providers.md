# LLM providers, connection checks and quota

Suncrow manages model profiles in **System → Model**. A profile stores the wire format, endpoint,
model, credentials, proxy, request limits and failover policy used by Agents and tasks. API keys are
encrypted on the server and are never returned to the browser.

The provider picker includes subscription plans, model vendors, aggregators and local runtimes. It
prefills the endpoint, suggested models and provider-specific headers where they are known, so most
hosted providers can be configured without opening the full advanced form.

## Quick setup

1. Open **System → Model** and choose **Create**.
2. Pick a provider. Fixed hosted endpoints with a recommended model open a one-screen setup: paste
   the API key and choose **Test agent & add**.
3. The test uses the same endpoint validation, proxy and streaming settings as a real Agent call. It
   asks the model to call a harmless probe tool and continue after the tool result, so chat-only
   endpoints that silently drop tools fail here instead of during a task. A profile is only created
   after the test succeeds.
4. Use **Advanced settings** when you need another model. This opens the full profile form.
5. New profiles are not activated automatically. Use **Set as active** on the card when the
   profile should become the default.

Use **Custom setup** in the page toolbar to skip the provider list and open an OpenAI-compatible
custom endpoint immediately. The same option is pinned directly below the provider search field, so
it is always visible without scrolling through the provider catalogue. Local Ollama, Bedrock
gateways and presets with an incomplete URL intentionally open the full form.

## Full profile form

The first screen keeps only the fields needed to identify and connect the model: name, format,
model, base URL and API key. Less frequently changed options are grouped into three collapsed
sections:

- **Network & headers** — proxy, session header, User-Agent and Bedrock gateway headers.
- **Limits & pricing** — RPS/RPM limits, context window and optional token prices.
- **Routing & model behavior** — pool priority, exclusions, streaming, output cap, thinking,
  reasoning effort and per-profile retry overrides.

A section shows a **Configured** badge when it contains non-default values. Open individual
sections as needed, or use **Custom settings** in the dialog title bar to expand or collapse all
three at once. This keeps routine credential changes short while preserving every advanced option.

## What a configured card shows

- **Chat** — the last successful chat-capable probe (plain completion or Agent tool loop), latency
  and relative check time.
- **Agent tools** — the last tool-loop test result: model → `tool_use` → tool result → model
  continuation, including the number of probe calls.
- **Balance** — remaining account credit where the provider exposes it.
- **Usage windows** — 5-hour, weekly, monthly, model-specific, token or credit windows returned by
  the provider, with a used-percentage bar and reset countdown.
- **Pool health** — the existing failover breaker state remains visible separately from the live
  provider check.
- **Unsupported quota** — shown as informational, not as a connection failure. Some providers only
  expose billing data after signing in to their console.

Use the refresh control inside a card to re-test that one provider's chat connection and quota. Use
the wrench control to run only the Agent tool-loop test. A successful Agent-tool probe already
completes a real chat turn, so it also records **Chat OK**; there is no second plain-completion
test.

## Manual and automatic checks

- **Check all connections** runs the plain chat test for every profile without changing quota or
  Agent-tool observations. It consumes completion tokens.
- **Refresh all quotas** reads every public balance or usage endpoint without running a model
  completion.
- Quotas refresh automatically every **5 minutes while the tab is visible**. Chat and Agent-tool
  tests are never run by that timer; they run on save or when the operator asks for one.
- Hidden tabs do not keep polling; returning to the page can trigger the next quota refresh.
- The backend bounds batch work to four concurrent checks and 100 profiles per request.
- Results are stored in `llm_provider_checks` and survive restarts. Editing a profile clears its
  old chat, Agent-tool and quota observations so stale data is never presented as current.

## Quota-aware failover

When the LLM pool is enabled, a fresh quota observation can remove an exhausted profile from the
routing order before a request is sent:

- A non-unlimited usage window at **100% used** blocks that profile until its reported reset time.
- A zero account balance blocks only when the provider returned no usage windows; subscription
  plans may legitimately have a zero cash balance while their rolling windows remain available.
- `unchecked`, `unsupported`, failed and observations older than **30 minutes** never block. Unknown
  state must not make a usable profile disappear from the pool.
- The quota gate is separate from the circuit breaker. The card and pool dialog show which profiles
  are waiting for a quota reset, while breaker cooldowns continue to show separately.

## Quota support

Quota coverage is provider-specific because vendors use different billing APIs and response
formats. Connection checks work for any configured provider; quota support is:

| Provider | Balance / credits | Usage windows |
| --- | --- | --- |
| DeepSeek | CNY and USD balance | — |
| Kimi / Moonshot CN and global | Account balance | — |
| OpenRouter | Remaining purchased credits | — |
| StepFun PAYG | Account balance | — |
| Command Code | Extra USD credit | 5-hour, weekly, plan credits |
| ModelScope | ModelScope credits | — |
| Ollama Cloud | Purchased balance | Monthly included allowance |
| Xiaomi PAYG | Account balance | — |
| Xiaomi Token Plan | — | Credit allowance and period |
| AiHubMix | Account balance | — |
| OpenCode Go | — | 5-hour, weekly and monthly |
| Zhipu / Z.ai PAYG | Account balance | — |
| Zhipu / Z.ai Coding Plan | — | 5-hour, weekly, MCP |
| MiniMax Coding Plan | — | 5-hour, weekly, model-specific |
| Kimi Code | — | 5-hour, weekly, monthly |
| Synthetic | — | 5-hour, weekly, subscription requests |
| OpenCode Zen | Console link only | — |
| StepFun plan | Console link only | — |
| SiliconFlow | Console link only | — |

Every other preset still supports connection testing. If a provider changes its billing endpoint,
the card reports the error and clears the previous quota observation instead of presenting stale
balance or usage data as current. A later refresh can repopulate it.

## OpenCode Go

The OpenCode Go preset uses:

```text
Base URL: https://opencode.ai/inference/go/openai/v1
Session header: x-opencode-session
```

Use a Console personal API key (`oc_sk_…`) from a workspace with an active OpenCode Go
subscription. Keep the provider preset's base URL and session header unless OpenCode changes its
API. Quota reads `https://opencode.ai/zen/go/v1/usage` and displays rolling 5-hour, weekly and
monthly windows when returned.

## API

The console uses two authenticated endpoints:

```http
GET /api/llm/checks
```

Returns the last persisted observation for every profile.

```http
POST /api/llm/checks
Content-Type: application/json

{"ids": [1, 2], "mode": "both"}
```

- `ids` may be omitted or empty to check every profile.
- `mode` is `both`, `connection`, `agent` or `quota`. `both` means chat connection plus quota;
  `agent` runs only the tool-loop probe.
- A status of `unchecked` means no observation exists yet.
- A quota status of `unsupported` means the provider has no public billing endpoint; it does not
  mean the API key is invalid.

## Security notes

- Credentials remain server-side and are never included in the check response.
- Connection and quota requests reuse Suncrow's URL guard, SSRF checks, redirect policy, proxy
  support and TLS validation.
- The Agent-tool check sends two small completion requests: one to obtain the probe tool call and
  one to continue after the tool result. The plain chat check sends one completion. Both consume
  tokens. Quota requests do not run a model; they call the provider's billing API and may be
  rate-limited by that vendor.
- HTTP endpoint literals and private network targets remain blocked unless the deployment
  explicitly allows that route.

## Troubleshooting

### `endpoint URL host is not allowed`

The base URL does not pass Suncrow's network guard. Check for a typo, a private or loopback host,
plain HTTP, or a DNS override that resolves to a non-public address.

- Self-hosted Ollama, one-api, LiteLLM, vLLM, or similar endpoints: add the exact `host:port` to
  `SUNCROW_LLM_PRIVATE_ENDPOINTS` (comma-separated, for example
  `host.docker.internal:11434,192.168.1.10:8000`). A hostname without the port does not match.
- Behind Clash/Mihomo fake-IP DNS, set `SUNCROW_LLM_TRUST_FAKE_IP=1` only when that behavior is
  intentional. It allows **HTTPS hostnames** resolving to `198.18.0.0/15`; IP literals and plain
  HTTP stay blocked.

### Connection works but quota fails

The model API and billing API can require different permissions. Verify that the key belongs to the
same organization or workspace and has billing/usage read access. A quota `unsupported` result is
expected for providers without a public endpoint.

### OpenCode Go connection fails

Confirm that the key is an OpenCode Console personal key, the workspace has an active Go
subscription, the base URL is the preset URL above, and `x-opencode-session` is still present in the
advanced settings.
