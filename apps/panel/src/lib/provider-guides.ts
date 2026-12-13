import type { Provider } from "@/lib/api";

/**
 * How a provider is connected from the panel, and the guided steps shown for it.
 * Web-login providers drive a signed-in website with a pasted cookie/token;
 * that may violate the site's terms (noted once in the UI and the docs).
 */
export type ConnectKind = "cookie" | "token" | "oauth" | "local" | "apikey";

export type ProviderGuide = {
  kind: ConnectKind;
  title: string;
  steps: string[];
  credentialLabel: string;
  placeholder: string;
  siteUrl?: string;
  /** Local CLI/app providers: binary name the server looks for. */
  binary?: string;
  installCommand?: string;
  loginCommand?: string;
};

const cookieSteps = (site: string, cookie: string): string[] => [
  `Sign in at ${site} in your browser and open a chat so the session is active.`,
  "Open DevTools (F12), then Application → Cookies, or Network → pick a chat request.",
  `Copy ${cookie}.`,
  "Paste it below as an account, then use Test connection. It is encrypted on this computer and never leaves it except to that site.",
];

const tokenSteps = (site: string): string[] => [
  `Sign in at ${site} in your browser.`,
  "Open DevTools (F12) → Network, send a short message, and pick the chat request.",
  "Copy only the value after “Bearer” in the Authorization header.",
  "Paste it below as an account, then use Test connection. Tokens expire — paste a fresh one when calls start failing with 401.",
];

const localSteps = (name: string, install: string, login: string): string[] => [
  `Install ${name}: ${install}`,
  `Sign in once from a terminal: ${login}`,
  "Come back here — WowRouter detects the binary and talks to it locally. No key to paste.",
  "Use Test connection to send a short prompt through it.",
];

const guides: Record<string, ProviderGuide> = {
  // ---- Web-login (cookie / session) ----
  "poe-web": {
    kind: "cookie", title: "Paste your Poe p-b cookie", siteUrl: "https://poe.com",
    steps: cookieSteps("poe.com", "the value of the p-b cookie (Application → Cookies → poe.com)"),
    credentialLabel: "p-b cookie", placeholder: "Paste the p-b cookie value",
  },
  "chatgpt-web": {
    kind: "cookie", title: "Paste your ChatGPT session cookie", siteUrl: "https://chatgpt.com",
    steps: cookieSteps("chatgpt.com", "the __Secure-next-auth.session-token cookie, or the whole Cookie header from a chat request"),
    credentialLabel: "Session cookie", placeholder: "Paste the session cookie or Cookie header",
  },
  "chatgpt-web-codex": {
    kind: "cookie", title: "Paste your ChatGPT session cookie", siteUrl: "https://chatgpt.com",
    steps: cookieSteps("chatgpt.com", "the __Secure-next-auth.session-token cookie, or the whole Cookie header from a chat request"),
    credentialLabel: "Session cookie", placeholder: "Paste the session cookie or Cookie header",
  },
  "gemini-web": {
    kind: "cookie", title: "Paste your Google session cookies", siteUrl: "https://gemini.google.com",
    steps: cookieSteps("gemini.google.com", "the __Secure-1PSID and __Secure-1PSIDTS cookies (paste the whole Cookie header — both are needed)"),
    credentialLabel: "Session cookies", placeholder: "Paste the Cookie header (__Secure-1PSID=…; __Secure-1PSIDTS=…)",
  },
  "perplexity-web": {
    kind: "cookie", title: "Paste your Perplexity session cookie", siteUrl: "https://www.perplexity.ai",
    steps: cookieSteps("perplexity.ai", "the next-auth.session-token cookie, or the whole Cookie header"),
    credentialLabel: "Session cookie", placeholder: "Paste the session cookie or Cookie header",
  },
  "v0-vercel-web": {
    kind: "cookie", title: "Paste your v0 session cookie", siteUrl: "https://v0.app",
    steps: cookieSteps("v0.app", "the session cookie from a chat request (whole Cookie header works)"),
    credentialLabel: "Session cookie", placeholder: "Paste the session cookie or Cookie header",
  },
  "venice-web": {
    kind: "cookie", title: "Paste your Venice session cookie", siteUrl: "https://venice.ai",
    steps: cookieSteps("venice.ai", "the session cookie from a chat request (whole Cookie header works)"),
    credentialLabel: "Session cookie", placeholder: "Paste the session cookie or Cookie header",
  },
  "kimi-web": {
    kind: "token", title: "Paste your Kimi access token", siteUrl: "https://www.kimi.com",
    steps: tokenSteps("kimi.com"),
    credentialLabel: "Access token", placeholder: "Paste the bearer token",
  },
  "zai-web": {
    kind: "token", title: "Paste your Z.ai access token", siteUrl: "https://chat.z.ai",
    steps: tokenSteps("chat.z.ai"),
    credentialLabel: "Access token", placeholder: "Paste the bearer token",
  },
  "doubao-web": {
    kind: "cookie", title: "Paste your Doubao session cookie", siteUrl: "https://www.doubao.com",
    steps: cookieSteps("doubao.com", "the session cookie from a chat request (whole Cookie header works)"),
    credentialLabel: "Session cookie", placeholder: "Paste the session cookie or Cookie header",
  },
  "yuanbao-web": {
    kind: "cookie", title: "Paste your Yuanbao session cookie", siteUrl: "https://yuanbao.tencent.com",
    steps: cookieSteps("yuanbao.tencent.com", "the session cookie from a chat request (whole Cookie header works)"),
    credentialLabel: "Session cookie", placeholder: "Paste the session cookie or Cookie header",
  },
  "notion-web": {
    kind: "cookie", title: "Paste your Notion session cookie", siteUrl: "https://www.notion.so",
    steps: cookieSteps("notion.so", "the token_v2 cookie"),
    credentialLabel: "token_v2 cookie", placeholder: "Paste the token_v2 cookie value",
  },
  "copilot-m365-web": {
    kind: "token", title: "Paste a Microsoft 365 Copilot access token", siteUrl: "https://copilot.microsoft.com",
    steps: tokenSteps("copilot.microsoft.com"),
    credentialLabel: "Access token", placeholder: "Paste the bearer token",
  },
  "adobe-firefly": {
    kind: "token", title: "Paste your Adobe Firefly bearer token", siteUrl: "https://firefly.adobe.com",
    steps: [
      "Sign in at firefly.adobe.com and generate one image so the session is active.",
      "Open DevTools (F12) → Network and pick the generate request.",
      "Copy only the value after “Bearer” in the Authorization header.",
      "Paste it below. Firefly is image generation — calls go to the images endpoint, not chat.",
    ],
    credentialLabel: "Bearer token", placeholder: "Paste the bearer token",
  },
  kilocode: {
    kind: "token", title: "Paste a Kilo Code token (recommended)",
    steps: [
      "Kilo Code has no public OAuth client id, so one-click sign-in needs KILOCODE_OAUTH_CLIENT_ID set on the server.",
      "Easier: sign in at kilocode.ai, open your profile / API tokens, and create or copy a token.",
      "Paste the token below as an account — that path always works, no client id needed.",
      "Use Test connection to confirm.",
    ],
    credentialLabel: "Kilo Code token", placeholder: "Paste your Kilo Code token",
    siteUrl: "https://kilocode.ai",
  },
  // ---- Local CLI / app ----
  auggie: {
    kind: "local", title: "Local Augment CLI (auggie)", binary: "auggie",
    installCommand: "npm install -g @augmentcode/auggie", loginCommand: "auggie login",
    steps: localSteps("the Augment CLI", "npm install -g @augmentcode/auggie", "auggie login"),
    credentialLabel: "—", placeholder: "",
  },
  "codex-app-server": {
    kind: "local", title: "Local Codex app-server", binary: "codex",
    installCommand: "npm install -g @openai/codex", loginCommand: "codex login",
    steps: localSteps("the Muse", "npm install -g @openai/codex", "codex login"),
    credentialLabel: "—", placeholder: "",
  },
  "devin-cli": {
    kind: "local", title: "Local Devin CLI", binary: "devin",
    installCommand: "curl -fsSL https://cli.devin.ai/install.sh | bash", loginCommand: "devin auth login",
    steps: localSteps("the Devin CLI", "curl -fsSL https://cli.devin.ai/install.sh | bash", "devin auth login"),
    credentialLabel: "—", placeholder: "",
  },
  "devin-cli-agentic": {
    kind: "local", title: "Local Devin CLI (agentic)", binary: "devin",
    installCommand: "curl -fsSL https://cli.devin.ai/install.sh | bash", loginCommand: "devin auth login",
    steps: localSteps("the Devin CLI", "curl -fsSL https://cli.devin.ai/install.sh | bash", "devin auth login"),
    credentialLabel: "—", placeholder: "",
  },
  "devin-desktop": {
    kind: "local", title: "Devin desktop app", binary: "devin",
    installCommand: "Install the Devin desktop app from devin.ai", loginCommand: "Sign in inside the app",
    steps: [
      "Install the Devin desktop app and sign in inside it.",
      "Keep the app installed on this computer — WowRouter talks to its local session.",
      "Use Test connection. If it cannot find the app, install the Devin CLI instead and use devin-cli.",
    ],
    credentialLabel: "—", placeholder: "",
  },
  zcode: {
    kind: "local", title: "Local ZCode CLI", binary: "zcode",
    installCommand: "Install ZCode from z.ai", loginCommand: "zcode login",
    steps: localSteps("ZCode", "install it from z.ai", "zcode login"),
    credentialLabel: "—", placeholder: "",
  },
  zed: {
    kind: "local", title: "Import from Zed", binary: "zed",
    steps: [
      "Install Zed and sign in (or add your model provider keys) inside Zed.",
      "Click Import below — WowRouter reads the credentials Zed stored in your OS keychain.",
      "Nothing is uploaded; the import stays on this computer.",
      "Use Test connection to confirm.",
    ],
    credentialLabel: "—", placeholder: "",
  },
  "zed-hosted": {
    kind: "token", title: "Paste your Zed hosted token", siteUrl: "https://zed.dev",
    steps: tokenSteps("zed.dev"),
    credentialLabel: "Access token", placeholder: "Paste the bearer token",
  },
  // ---- OAuth providers with a non-OpenAI chat API (executor-backed) ----
  "qwenwork-enterprise": {
    kind: "oauth", title: "Sign in to QwenWork Enterprise",
    steps: ["Use Sign in below and approve access in the browser.", "WowRouter exchanges the code and stores the token encrypted on this computer.", "Use Test connection to confirm."],
    credentialLabel: "Access token", placeholder: "Or paste an access token",
  },
  renderhour: {
    kind: "oauth", title: "Sign in to Renderhour",
    steps: ["Use Sign in below and approve access in the browser.", "WowRouter exchanges the code and stores the token encrypted on this computer.", "Use Test connection to confirm."],
    credentialLabel: "Access token", placeholder: "Or paste an access token",
  },
};

/** Web-login slugs that follow the generic cookie flow. */
const genericWeb = new Set([
  "adapta-web", "blackbox-web", "chatplayground", "command-code", "conol-web",
  "huggingchat", "hyperagent", "inner-ai", "lmarena", "maxai", "muse-spark-web",
  "notrack-web", "promptql", "syntx", "tencent-aistudio-web", "tinycms-web",
  "twinmind", "uc", "veoaifree-web", "cloudflare-playground",
]);

export function providerGuide(provider: Provider | null): ProviderGuide | null {
  if (!provider) return null;
  const known = guides[provider.slug];
  if (known) return known;
  if (genericWeb.has(provider.slug) || provider.connectKind === "web" || provider.category === "Web Cookie") {
    const host = hostOf(provider.baseUrl) || provider.displayName;
    return {
      kind: "cookie",
      title: `Paste your ${provider.displayName} session cookie`,
      siteUrl: provider.docsUrl || undefined,
      steps: cookieSteps(host, "the session cookie from a chat request (the whole Cookie header works)"),
      credentialLabel: "Session cookie",
      placeholder: "Paste the session cookie or Cookie header",
    };
  }
  if (provider.connectKind === "local") {
    return {
      kind: "local",
      title: `Local ${provider.displayName}`,
      steps: [
        `Make sure ${provider.displayName} is installed and running on this computer.`,
        "Check the base URL below points at it (localhost by default).",
        "Use Test connection — no key to paste unless the app asks for one.",
      ],
      credentialLabel: "API key (if the app needs one)",
      placeholder: "Optional",
    };
  }
  if (provider.connectKind === "oauth" || provider.oauthFlow) {
    return {
      kind: "oauth",
      title: `Sign in to ${provider.displayName}`,
      steps: ["Use Sign in below and approve access in the browser.", "The token is stored encrypted on this computer.", "Use Test connection to confirm."],
      credentialLabel: "Access token",
      placeholder: "Or paste an access token",
    };
  }
  return null;
}

export function connectKindLabel(provider: Provider): string {
  const guide = providerGuide(provider);
  switch (guide?.kind ?? provider.connectKind) {
    case "cookie": return "Cookie paste";
    case "token": return "Token paste";
    case "oauth": return "OAuth sign-in";
    case "local": return "Local app / CLI";
    case "web": return "Web login";
    default: return "API key";
  }
}

/** Turn a raw provider error into a next step the user can act on. */
export function friendlyProviderError(message: string, provider: Provider | null): string {
  const text = message.toLowerCase();
  const guide = providerGuide(provider);
  if (/captcha|verify you are human|cloudflare|challenge|403/.test(text) && guide?.kind === "cookie") {
    return `The site asked for a captcha or blocked the session. Open ${hostOf(provider?.baseUrl) || "the site"} in your browser, solve it, send one message there, then paste a fresh cookie. (${message})`;
  }
  if (/401|unauthorized|expired|invalid.*(token|cookie|session)|session.*(expired|invalid)/.test(text)) {
    return guide?.kind === "cookie"
      ? `That cookie looks expired or invalid. Sign in again in your browser and paste a fresh cookie. (${message})`
      : `That token looks expired or invalid. Paste a fresh one, or sign in again. (${message})`;
  }
  if (/no such file|not found|executable|spawn|enoent|not installed/.test(text) && guide?.kind === "local") {
    return `The local binary was not found on this computer.${guide.installCommand ? ` Install it with: ${guide.installCommand}` : ""} Then sign in and test again. (${message})`;
  }
  if (/429|rate.?limit|quota/.test(text)) {
    return `Rate limited or out of quota right now. Wait, or add another account. (${message})`;
  }
  if (/timeout|timed out|deadline/.test(text)) {
    return `The provider did not answer in time. Check your connection and test again. (${message})`;
  }
  return message;
}

function hostOf(url: string | undefined): string {
  if (!url) return "";
  try {
    return new URL(url).host;
  } catch {
    return "";
  }
}
