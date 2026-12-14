import { getSession } from "@/lib/api";
import { useEffect, useState, type FormEvent } from "react";

async function postJSON<T>(path: string, body: unknown): Promise<T> {
  const response = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const data = (await response.json().catch(() => ({}))) as { error?: string };
  if (!response.ok) throw new Error(data.error || response.statusText);
  return data as T;
}

function b64urlToBuffer(value: string): ArrayBuffer {
  const padded = value.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (value.length % 4)) % 4);
  const binary = atob(padded);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes.buffer;
}

function bufferToB64url(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer);
  let binary = "";
  bytes.forEach((byte) => (binary += String.fromCharCode(byte)));
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

const field =
  "mt-4 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const primary =
  "mt-3 w-full rounded-lg bg-brand-500 px-4 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60";
const secondary =
  "mt-3 w-full rounded-lg border border-gray-200 px-4 py-2 text-sm dark:border-gray-700 dark:text-gray-200 disabled:opacity-60";

export default function LoginPage({ onSuccess }: { onSuccess: () => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [challenge, setChallenge] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [passwordOn, setPasswordOn] = useState(true);
  const [oidc, setOidc] = useState(false);

  useEffect(() => {
    getSession()
      .then((session) => {
        setPasswordOn(Boolean(session.password));
        setOidc(Boolean(session.oidc));
      })
      .catch(() => undefined);
  }, []);

  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not sign in");
    } finally {
      setBusy(false);
    }
  }

  function onSubmit(event: FormEvent) {
    event.preventDefault();
    void run(async () => {
      if (challenge) {
        await postJSON("/api/session/totp", { challenge, code });
        onSuccess();
        return;
      }
      const result = await postJSON<{ totpRequired?: boolean; challenge?: string }>("/api/session", {
        username: username.trim() || undefined,
        password,
      });
      if (result.totpRequired && result.challenge) {
        setChallenge(result.challenge);
        setCode("");
        return;
      }
      onSuccess();
    });
  }

  function signInWithPasskey() {
    void run(async () => {
      if (!window.PublicKeyCredential) throw new Error("This browser does not support passkeys.");
      const options = await postJSON<{
        token: string;
        challenge: string;
        rpId: string;
        timeout: number;
        userVerification: string;
        allowCredentials: { id: string; type: string }[];
      }>("/api/session/passkey/options", { username: username.trim() || undefined });
      const credential = (await navigator.credentials.get({
        publicKey: {
          challenge: b64urlToBuffer(options.challenge),
          rpId: options.rpId,
          timeout: options.timeout,
          userVerification: options.userVerification as UserVerificationRequirement,
          allowCredentials: options.allowCredentials.map((item) => ({
            id: b64urlToBuffer(item.id),
            type: "public-key" as const,
          })),
        },
      })) as PublicKeyCredential | null;
      if (!credential) throw new Error("Passkey sign-in was cancelled.");
      const response = credential.response as AuthenticatorAssertionResponse;
      await postJSON("/api/session/passkey/verify", {
        token: options.token,
        credential: {
          id: credential.id,
          rawId: bufferToB64url(credential.rawId),
          type: credential.type,
          response: {
            clientDataJSON: bufferToB64url(response.clientDataJSON),
            authenticatorData: bufferToB64url(response.authenticatorData),
            signature: bufferToB64url(response.signature),
            userHandle: response.userHandle ? bufferToB64url(response.userHandle) : "",
          },
        },
      });
      onSuccess();
    });
  }

  return (
    <div className="flex min-h-dvh items-center justify-center bg-gray-50 px-4 dark:bg-gray-950">
      <form onSubmit={onSubmit} className="panel-card w-full max-w-sm p-6">
        <p className="text-lg font-semibold text-gray-900 dark:text-white">WowRouter</p>
        <p className="mt-1 text-sm text-gray-500">This panel asks you to sign in.</p>
        {error && <p className="mt-3 text-sm text-error-500">{error}</p>}
        {oidc && !challenge && (
          <a href="/api/oidc/start" className="mt-4 block rounded-lg border border-gray-200 px-4 py-2 text-center text-sm dark:border-gray-700">
            Continue with SSO
          </a>
        )}
        {passwordOn && !challenge && (
          <>
            <input
              type="text"
              autoComplete="username"
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              placeholder="Username (leave empty for panel password)"
              className={field}
            />
            <input
              type="password"
              autoFocus
              autoComplete="current-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="Password"
              className={field}
            />
            <button type="submit" disabled={busy || password.length === 0} className={primary}>
              Sign in
            </button>
            <button type="button" disabled={busy} onClick={signInWithPasskey} className={secondary}>
              Sign in with passkey
            </button>
          </>
        )}
        {challenge && (
          <>
            <p className="mt-4 text-sm text-gray-600 dark:text-gray-300">
              Enter the 6-digit code from your authenticator app.
            </p>
            <input
              type="text"
              autoFocus
              inputMode="numeric"
              autoComplete="one-time-code"
              value={code}
              onChange={(event) => setCode(event.target.value)}
              placeholder="6-digit code"
              className={field}
            />
            <button type="submit" disabled={busy || code.length !== 6} className={primary}>
              Verify code
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={() => {
                setChallenge("");
                setCode("");
                setError("");
              }}
              className={secondary}
            >
              Back to password
            </button>
          </>
        )}
      </form>
    </div>
  );
}
