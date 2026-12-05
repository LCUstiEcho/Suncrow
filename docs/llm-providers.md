# LLM providers, connection checks and quota

Suncrow manages model profiles in **System → LLM**. A profile stores the wire format, endpoint,
model, credentials, proxy, request limits and failover policy used by Agents and tasks. API keys are
encrypted on the server and are never returned to the browser.

The provider picker includes subscription plans, model vendors, aggregators and local runtimes. It
prefills the endpoint, suggested models and provider-specific headers where they are known, so most
hosted providers can be configured without opening the full advanced form.

## Quick setup

1. Open **System → LLM** and choose **Create**.
2. Pick a provider. Fixed hosted endpoints with a recommended model open a one-screen setup: paste
   the API key and choose **Test & add**.
3. The test uses the same endpoint validation, proxy and streaming settings as a real Agent call.
   A profile is only created after the test succeeds.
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

- **Connection** — the last real test result, latency and relative check time.
- **Balance** — remaining account credit where the provider exposes it.
- **Usage windows** — 5-hour, weekly, monthly, model-specific, token or credit windows returned by
  the provider, with a used-percentage bar and reset countdown.
- **Pool health** — the existing failover breaker state remains visible separately from the live
  provider check.
- **Unsupported quota** — shown as informational, not as a connection failure. Some providers only
  expose billing data after signing in to their console.

Use the refresh control inside a card to re-test that one provider's connection and quota.

## Manual and automatic checks

- **Check all connections** tests every profile without changing its quota observation.
- **Refresh all quotas** reads every public balance or usage endpoint without running a model
  completion.
- The page refreshes both dimensions every **5 minutes while the tab is visible**. Hidden tabs do
  not keep polling; returning to the page can trigger the next refresh immediately.
- The backend bounds batch work to four concurrent checks and 100 profiles per request.
- Results are stored in `llm_provider_checks` and survive restarts. Editing a profile clears its
  old observation so stale balance or health data is never presented as current.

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
- `mode` is `both`, `connection` or `quota`.
- A status of `unchecked` means no observation exists yet.
- A quota status of `unsupported` means the provider has no public billing endpoint; it does not
  mean the API key is invalid.

## Security notes

- Credentials remain server-side and are never included in the check response.
- Connection and quota requests reuse Suncrow's URL guard, SSRF checks, redirect policy, proxy
  support and TLS validation.
- Checks do not send prompts or consume completion tokens. Quota requests do call the provider's
  billing API and may be rate-limited by that vendor.
- HTTP endpoint literals and private network targets remain blocked unless the deployment
  explicitly allows that route.

## Troubleshooting

### `endpoint URL host is not allowed`

The base URL does not pass Suncrow's network guard. Check for a typo, a private or loopback host,
plain HTTP, or a DNS override that resolves to a non-public address. Behind Clash/Mihomo fake-IP DNS,
set `SUNCROW_LLM_TRUST_FAKE_IP=1` only when that behavior is intentional.

### Connection works but quota fails

The model API and billing API can require different permissions. Verify that the key belongs to the
same organization or workspace and has billing/usage read access. A quota `unsupported` result is
expected for providers without a public endpoint.

### OpenCode Go connection fails

Confirm that the key is an OpenCode Console personal key, the workspace has an active Go
subscription, the base URL is the preset URL above, and `x-opencode-session` is still present in the
advanced settings.
