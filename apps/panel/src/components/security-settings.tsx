import { useCallback, useEffect, useState } from "react";

/**
 * Panel security: TOTP two-factor, WebAuthn passkeys and RBAC users.
 * Everything is off by default and the server refuses to enable any of it
 * until a panel password is set (and then only for an admin session).
 * Passkeys are ES256 with attestation "none" only and need a secure
 * context — http://localhost / http://127.0.0.1 qualify, other plain-http
 * hosts do not. Mounted by SettingsPage; this component is self-contained.
 */

type Role = "admin" | "operator" | "viewer";
type PanelUser = { id: string; username: string; role: Role; totpEnabled: boolean; createdAt: string };
type PanelPasskey = { id: string; name: string; signCount: number; createdAt: string };
type SecurityStatus = {
  passwordOn: boolean;
  totpEnabled: boolean;
  passkeys: PanelPasskey[];
  users: PanelUser[];
  role: Role;
  userId: string;
};

const field =
  "h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const button =
  "rounded-lg bg-brand-500 px-4 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60";
const ghost =
  "rounded-lg border border-gray-200 px-3 py-1.5 text-sm dark:border-gray-700 dark:text-gray-200 disabled:opacity-60";

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, {
    ...init,
    headers: { "Content-Type": "application/json", ...init?.headers },
  });
  if (response.status === 204) return undefined as T;
  const data = (await response.json().catch(() => ({}))) as { error?: string };
  if (!response.ok) {
    if (response.status === 401 && data.error === "Sign in to use the panel.") {
      window.dispatchEvent(new Event("wowrouter-auth"));
    }
    throw new Error(data.error || response.statusText);
  }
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

export function SecuritySettings() {
  const [status, setStatus] = useState<SecurityStatus | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [enroll, setEnroll] = useState<{ secret: string; otpauthUrl: string } | null>(null);
  const [code, setCode] = useState("");
  const [disablePassword, setDisablePassword] = useState("");
  const [disableCode, setDisableCode] = useState("");
  const [passkeyName, setPasskeyName] = useState("");
  const [newUser, setNewUser] = useState({ username: "", password: "", role: "viewer" as Role });

  const load = useCallback(async () => {
    try {
      setStatus(await request<SecurityStatus>("/api/security/status"));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not load security settings");
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function act(fn: () => Promise<string>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      setNotice(await fn());
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Something went wrong");
    } finally {
      setBusy(false);
    }
  }

  const startEnroll = () =>
    act(async () => {
      const result = await request<{ secret: string; otpauthUrl: string }>("/api/security/totp/enroll", {
        method: "POST",
        body: JSON.stringify({}),
      });
      setEnroll(result);
      return "Add the secret to your authenticator app, then confirm with a code. The secret is shown only now.";
    });

  const confirmEnroll = () =>
    act(async () => {
      await request("/api/security/totp/confirm", { method: "POST", body: JSON.stringify({ code }) });
      setEnroll(null);
      setCode("");
      return "TOTP is on. Sign-in now asks for a code after the password.";
    });

  const disableTotp = () =>
    act(async () => {
      await request("/api/security/totp/disable", {
        method: "POST",
        body: JSON.stringify({ password: disablePassword, code: disableCode }),
      });
      setDisablePassword("");
      setDisableCode("");
      return "TOTP is off.";
    });

  const registerPasskey = () =>
    act(async () => {
      if (!window.PublicKeyCredential) throw new Error("This browser does not support passkeys.");
      const options = await request<{
        token: string;
        challenge: string;
        rp: { id: string; name: string };
        user: { id: string; name: string; displayName: string };
        pubKeyCredParams: { type: string; alg: number }[];
        timeout: number;
        attestation: string;
        authenticatorSelection: { residentKey: string; userVerification: string };
        excludeCredentials: { id: string; type: string }[];
      }>("/api/security/passkeys/options", { method: "POST", body: JSON.stringify({ name: passkeyName }) });
      const credential = (await navigator.credentials.create({
        publicKey: {
          challenge: b64urlToBuffer(options.challenge),
          rp: options.rp,
          user: { ...options.user, id: b64urlToBuffer(options.user.id) },
          pubKeyCredParams: options.pubKeyCredParams as PublicKeyCredentialParameters[],
          timeout: options.timeout,
          attestation: options.attestation as AttestationConveyancePreference,
          authenticatorSelection: options.authenticatorSelection as AuthenticatorSelectionCriteria,
          excludeCredentials: options.excludeCredentials.map((item) => ({
            id: b64urlToBuffer(item.id),
            type: "public-key" as const,
          })),
        },
      })) as PublicKeyCredential | null;
      if (!credential) throw new Error("Passkey creation was cancelled.");
      const response = credential.response as AuthenticatorAttestationResponse;
      await request("/api/security/passkeys/verify", {
        method: "POST",
        body: JSON.stringify({
          token: options.token,
          name: passkeyName,
          credential: {
            id: credential.id,
            rawId: bufferToB64url(credential.rawId),
            type: credential.type,
            response: {
              clientDataJSON: bufferToB64url(response.clientDataJSON),
              attestationObject: bufferToB64url(response.attestationObject),
            },
          },
        }),
      });
      setPasskeyName("");
      return "Passkey registered. You can now sign in with it.";
    });

  const deletePasskey = (id: string) =>
    act(async () => {
      await request(`/api/security/passkeys/${id}`, { method: "DELETE" });
      return "Passkey removed.";
    });

  const createUser = () =>
    act(async () => {
      await request("/api/security/users", { method: "POST", body: JSON.stringify(newUser) });
      setNewUser({ username: "", password: "", role: "viewer" });
      return "User created.";
    });

  const changeRole = (user: PanelUser, role: Role) =>
    act(async () => {
      await request(`/api/security/users/${user.id}`, {
        method: "PUT",
        body: JSON.stringify({ username: user.username, role }),
      });
      return `${user.username} is now ${role}.`;
    });

  const deleteUser = (user: PanelUser) =>
    act(async () => {
      await request(`/api/security/users/${user.id}`, { method: "DELETE" });
      return `${user.username} deleted.`;
    });

  if (!status) {
    return (
      <div className="border-t border-gray-100 pt-4 dark:border-gray-800">
        <p className="text-xs tracking-wide text-gray-500 uppercase">Security</p>
        {error ? <p className="mt-2 text-sm text-error-500">{error}</p> : <p className="mt-2 text-sm text-gray-500">Loading…</p>}
      </div>
    );
  }

  const isAdmin = status.role === "admin";

  return (
    <div className="border-t border-gray-100 pt-4 dark:border-gray-800">
      <p className="text-xs tracking-wide text-gray-500 uppercase">Security</p>
      <p className="mt-1 text-sm text-gray-600 dark:text-gray-300">
        Two-factor codes, passkeys, and user accounts with roles. All <strong>off by default</strong>; a panel
        password must be on first, and only an admin can change these settings. Viewer accounts are read-only,
        operators can change settings but not security or backups.
      </p>
      {!status.passwordOn && (
        <p className="mt-2 text-sm text-amber-700 dark:text-amber-300">
          Set a panel password above before enabling TOTP, passkeys, or user accounts.
        </p>
      )}
      {status.passwordOn && !isAdmin && (
        <p className="mt-2 text-sm text-gray-500">You are signed in as {status.role}; security settings are read-only for you.</p>
      )}
      {error && <p className="mt-2 text-sm text-error-500">{error}</p>}
      {notice && <p className="mt-2 text-sm text-success-600">{notice}</p>}

      <div className="mt-4 space-y-5">
        <section>
          <p className="text-sm font-medium text-gray-900 dark:text-white">
            Authenticator app (TOTP){" "}
            <span className="rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-500 dark:bg-white/10">
              {status.totpEnabled ? "On" : "Off"}
            </span>
          </p>
          {!status.totpEnabled && !enroll && (
            <button className={`${button} mt-2`} disabled={busy || !status.passwordOn || !isAdmin} onClick={startEnroll}>
              Set up TOTP
            </button>
          )}
          {enroll && (
            <div className="mt-2 space-y-2">
              <p className="text-sm text-gray-600 dark:text-gray-300">
                Secret: <code className="font-mono break-all">{enroll.secret}</code>
              </p>
              <p className="text-sm break-all text-gray-500">
                <a className="underline" href={enroll.otpauthUrl}>
                  {enroll.otpauthUrl}
                </a>
              </p>
              <div className="flex gap-2">
                <input
                  className={field}
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  placeholder="6-digit code"
                  value={code}
                  onChange={(event) => setCode(event.target.value)}
                />
                <button className={button} disabled={busy || code.length !== 6} onClick={confirmEnroll}>
                  Confirm
                </button>
              </div>
            </div>
          )}
          {status.totpEnabled && (
            <div className="mt-2 flex flex-wrap gap-2">
              <input
                className={`${field} max-w-52`}
                type="password"
                placeholder="Current password"
                value={disablePassword}
                onChange={(event) => setDisablePassword(event.target.value)}
              />
              <input
                className={`${field} max-w-36`}
                inputMode="numeric"
                autoComplete="one-time-code"
                placeholder="6-digit code"
                value={disableCode}
                onChange={(event) => setDisableCode(event.target.value)}
              />
              <button className={ghost} disabled={busy || !isAdmin || disableCode.length !== 6} onClick={disableTotp}>
                Turn off TOTP
              </button>
            </div>
          )}
        </section>

        <section>
          <p className="text-sm font-medium text-gray-900 dark:text-white">Passkeys</p>
          <p className="mt-1 text-sm text-gray-500">
            ES256 passkeys for this host name only — register and sign in using the same name (localhost and
            127.0.0.1 are different passkeys).
          </p>
          {status.passkeys.length > 0 && (
            <ul className="mt-2 space-y-1">
              {status.passkeys.map((passkey) => (
                <li key={passkey.id} className="flex items-center justify-between text-sm text-gray-700 dark:text-gray-200">
                  <span>
                    {passkey.name} <span className="text-gray-400">· added {passkey.createdAt.slice(0, 10)}</span>
                  </span>
                  <button className={ghost} disabled={busy || !isAdmin} onClick={() => deletePasskey(passkey.id)}>
                    Delete
                  </button>
                </li>
              ))}
            </ul>
          )}
          <div className="mt-2 flex gap-2">
            <input
              className={field}
              placeholder="Passkey name (e.g. Laptop)"
              value={passkeyName}
              onChange={(event) => setPasskeyName(event.target.value)}
            />
            <button className={button} disabled={busy || !status.passwordOn || !isAdmin} onClick={registerPasskey}>
              Add passkey
            </button>
          </div>
        </section>

        <section>
          <p className="text-sm font-medium text-gray-900 dark:text-white">Users</p>
          <p className="mt-1 text-sm text-gray-500">
            The single panel password always signs in as admin. Extra accounts sign in with their username.
          </p>
          {status.users.length > 0 && (
            <ul className="mt-2 space-y-1">
              {status.users.map((user) => (
                <li key={user.id} className="flex flex-wrap items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
                  <span className="font-medium">{user.username}</span>
                  {user.totpEnabled && <span className="text-xs text-gray-400">TOTP on</span>}
                  <select
                    className="h-8 rounded-lg border border-gray-200 bg-white px-2 text-sm dark:border-gray-700 dark:bg-white/5 dark:text-white"
                    value={user.role}
                    disabled={busy || !isAdmin}
                    onChange={(event) => changeRole(user, event.target.value as Role)}
                  >
                    <option value="admin">admin</option>
                    <option value="operator">operator</option>
                    <option value="viewer">viewer</option>
                  </select>
                  <button className={ghost} disabled={busy || !isAdmin} onClick={() => deleteUser(user)}>
                    Delete
                  </button>
                </li>
              ))}
            </ul>
          )}
          <div className="mt-2 flex flex-wrap gap-2">
            <input
              className={`${field} max-w-44`}
              placeholder="Username"
              value={newUser.username}
              onChange={(event) => setNewUser({ ...newUser, username: event.target.value })}
            />
            <input
              className={`${field} max-w-44`}
              type="password"
              placeholder="Password (8+ chars)"
              value={newUser.password}
              onChange={(event) => setNewUser({ ...newUser, password: event.target.value })}
            />
            <select
              className="h-10 rounded-lg border border-gray-200 bg-white px-2 text-sm dark:border-gray-700 dark:bg-white/5 dark:text-white"
              value={newUser.role}
              onChange={(event) => setNewUser({ ...newUser, role: event.target.value as Role })}
            >
              <option value="admin">admin</option>
              <option value="operator">operator</option>
              <option value="viewer">viewer</option>
            </select>
            <button
              className={button}
              disabled={busy || !status.passwordOn || !isAdmin || newUser.username.length < 3 || newUser.password.length < 8}
              onClick={createUser}
            >
              Add user
            </button>
          </div>
        </section>
      </div>
    </div>
  );
}
