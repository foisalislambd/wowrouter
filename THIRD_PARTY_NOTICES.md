# Third-party notices

## OmniRoute

Provider names, base URLs, public model ids, and a small set of static request headers in `apps/server/internal/catalog` are derived from the MIT-licensed OmniRoute registry at commit `6712946e` (https://github.com/cheaper-inference/OmniRoute).

MIT License

Copyright (c) 2026 Cheaper Inference - Created by Diego Souza https://github.com/diegosouzapw

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

The public OAuth client identifiers in `apps/server/internal/oauthpub` are the same masked installed-app client ids OmniRoute embeds for PKCE and device sign-in. They are public client identifiers, not per-user secrets.

WowRouter does not bundle OmniRoute's native `wreq-js` transport, the `codex-chatgpt-web` vendor tree, or the GCF / LLMLingua / Omniglyph compression weights described in OmniRoute's own `THIRD_PARTY_NOTICES.md`.
