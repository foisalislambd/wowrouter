# Third-party notices

## OmniRoute

Provider names, base URLs, public model ids, and a small set of static request headers in `apps/server/internal/catalog` are derived from the MIT-licensed OmniRoute registry at commit `6712946e` (https://github.com/cheaper-inference/OmniRoute).

MIT License

Copyright (c) 2026 Cheaper Inference - Created by Diego Souza https://github.com/diegosouzapw

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

The public OAuth client identifiers in `apps/server/internal/oauthpub` are the same masked installed-app client ids OmniRoute embeds for PKCE and device sign-in. They are public client identifiers, not per-user secrets.

The Cursor Connect body, Kiro EventStream reader, Antigravity Cloud Code envelope, DeepSeekHashV1 proof (KECCAK-p with 23 rounds), the Grok, Claude, DeepSeek, and T3 web request shapes, and the UC, v0, Venice, VeoFree, Yuanbao, Z.ai, Zed, Gemini, ChatGPT and Cloudflare Playground web request/stream shapes (including the Z.ai request signature and the cf_agent frames) in `apps/server/internal/provider/exec` follow OmniRoute's executors at the same commit. They are a Go port of those request and response layouts, not a copy of the TypeScript sources. The same applies to the remaining OmniRoute-parity executors in that package: the Adapta, Blackbox, ChatPlayground, Command Code, Conol, Copilot M365, Devin Desktop, Doubao, HuggingChat, Hyperagent, Inner AI, and Kimi web shapes; the LMArena, MaxAI, Muse Spark, Notion, NoTrack, Perplexity, Poe, PromptQL, Syntx, Tencent AI Studio, TinyCMS, and Twinmind web shapes; and the local/media providers (Auggie, Codex app-server, Devin CLI, ZCode, Zed keychain import, QwenWork, RenderHour, Adobe Firefly, Kilo Code device sign-in); and the suspect-row executors (Replicate, NLP Cloud, 1min.AI, Trae, Freebuff, KIE, Qoder including its qodercli PAT path, Dario local-proxy passthrough, Grok CLI, MiniMax Code, GitLab Duo).

Custom provider nodes (`/api/provider-nodes`, the Custom providers panel page) follow the behaviour of OmniRoute's provider-nodes feature — user-added OpenAI- and Anthropic-compatible endpoints with a model prefix, connection test, and model discovery — reimplemented in Go and React, not a copy of the TypeScript sources.

The prompt-based tool-calling emulation for text-only executors (`<tool_call>` catalog injection and parsing in `apps/server/internal/provider/exec/stream.go`) follows the behavior of OmniRoute's web executors, reimplemented in Go.

The fusion and pipeline combo strategies in `apps/server/internal/httpapi/strategies.go` follow the behavior of OmniRoute's combo services (parallel panel with anonymized sources and a synthesizer, sequential steps with per-step prompts). They are a Go reimplementation, not a copy of the TypeScript sources.

Web-login calls use `github.com/refraction-networking/utls` (BSD-3-Clause) for a Chrome ClientHello. WowRouter does not bundle OmniRoute's native `wreq-js` transport, the `codex-chatgpt-web` vendor tree, or the GCF / LLMLingua / Omniglyph compression weights described in OmniRoute's own `THIRD_PARTY_NOTICES.md`. The compression engine layout in `apps/server/internal/assist` (Headroom SmartCrusher tabular compaction, the LLMLingua TinyBERT model registry entry, and OmniGlyph's fail-closed sidecar gating) follows OmniRoute's compression engines at the same commit, reimplemented in Go.

The guardrails in `apps/server/internal/guardrails` (PII and credential masking patterns, prompt-injection rules and severity thresholds, SECURITY_001 block shape) follow OmniRoute's `src/lib/guardrails`, `src/shared/utils/inputSanitizer.ts`, and `open-sse/utils/credentialPatterns.ts` behaviour, reimplemented in Go.

## uTLS

`github.com/refraction-networking/utls` is BSD-3-Clause. Copyright (c) 2017, Google Inc. and contributors. The license is in the module's LICENSE file.
