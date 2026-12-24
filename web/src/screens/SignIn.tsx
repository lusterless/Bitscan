import { useEffect, useState, type FormEvent } from "react";

import { api } from "../api/client";
import { toProblem, type ProblemInfo } from "../app/problems";
import {
  currentSession,
  nextScreen,
  setSession,
  type NextScreen,
} from "../app/session";
import { ProblemBanner } from "../components/ProblemBanner";

export interface SignInProps {
  readonly onSignedIn: (next: NextScreen) => void;
  readonly notice?: "password-changed";
}

type Failure =
  | { readonly kind: "rejected" }
  | { readonly kind: "unreachable" }
  | { readonly kind: "problem"; readonly problem: ProblemInfo };

// setTimeout fires at once for delays over 2^31 - 1 ms.
const MAX_TIMER_MS = 2_147_483_647;

/**
 * REQ-121. Username and password first; only when the manager answers 401
 * `totp_required` (password right, account has TOTP) does the code page follow
 * (owner decision 2026-12-25). The fields are emptied after every attempt. The
 * password is held in this component's state only while the code page is open;
 * the token goes nowhere (it lives in the HttpOnly cookie).
 */
export function SignIn({ onSignedIn, notice }: SignInProps) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  // Not null = the code page is shown.
  const [heldPassword, setHeldPassword] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [waitS, setWaitS] = useState<number | null>(null);
  const [failure, setFailure] = useState<Failure | null>(null);

  useEffect(() => {
    if (waitS === null) {
      return;
    }
    const timer = setTimeout(
      () => {
        setWaitS(null);
      },
      Math.min(waitS * 1000, MAX_TIMER_MS),
    );
    return () => {
      clearTimeout(timer);
    };
  }, [waitS]);

  async function submit(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();
    const onCodePage = heldPassword !== null;
    const body = {
      username,
      password: heldPassword ?? password,
      totp_code: onCodePage ? code : null,
    };
    setPassword("");
    setCode("");
    setFailure(null);
    setBusy(true);
    try {
      const { data, error, response } = await api.POST("/api/v1/auth/login", {
        body,
      });
      if (data !== undefined) {
        setHeldPassword(null);
        setSession(data);
        const view = currentSession();
        if (view !== null) {
          onSignedIn(nextScreen(view));
        }
        return;
      }
      const problem = toProblem(error, response);
      if (response.status === 401) {
        if (!onCodePage && problem.type === "totp_required") {
          setHeldPassword(body.password);
          return;
        }
        // #48: every refused sign-in looks the same, so `detail` is not shown.
        setFailure({ kind: "rejected" });
        return;
      }
      if (response.status === 429 && problem.retryAfterS !== null) {
        setWaitS(problem.retryAfterS);
      }
      setFailure({ kind: "problem", problem });
    } catch {
      setFailure({ kind: "unreachable" });
    } finally {
      setBusy(false);
    }
  }

  function back(): void {
    setHeldPassword(null);
    setCode("");
    setFailure(null);
  }

  const codePage = heldPassword !== null;
  return (
    <main className="auth-main">
      <h1>{codePage ? "Enter your TOTP code" : "Sign in"}</h1>
      <p className="page-subtitle">
        {codePage
          ? "Enter the 6-digit code from your authenticator app."
          : "Use your Bitscan account."}
      </p>
      {notice === "password-changed" && !codePage && (
        <p role="status" className="callout callout-success">
          Your password was changed. Sign in again.
        </p>
      )}
      {failure?.kind === "rejected" && (
        <p role="alert" className="callout callout-danger">
          {codePage
            ? "Sign-in failed. Wait for a new code, then try again."
            : "Sign-in failed. Check your username and password."}
        </p>
      )}
      {failure?.kind === "unreachable" && (
        <p role="alert" className="callout callout-danger">
          The manager is unavailable. Try again later.
        </p>
      )}
      {failure?.kind === "problem" && (
        <ProblemBanner problem={failure.problem} />
      )}
      <form
        className="form"
        onSubmit={(event) => {
          void submit(event);
        }}
      >
        {codePage ? (
          <label key="code">
            TOTP code
            <input
              name="totp_code"
              inputMode="numeric"
              autoComplete="one-time-code"
              autoFocus
              required
              value={code}
              onChange={(event) => {
                setCode(event.target.value);
              }}
            />
          </label>
        ) : (
          <>
            <label>
              Username
              <input
                name="username"
                autoComplete="username"
                required
                value={username}
                onChange={(event) => {
                  setUsername(event.target.value);
                }}
              />
            </label>
            <label>
              Password
              <input
                name="password"
                type="password"
                autoComplete="current-password"
                required
                value={password}
                onChange={(event) => {
                  setPassword(event.target.value);
                }}
              />
            </label>
          </>
        )}
        <button
          type="submit"
          className="btn btn-primary btn-block"
          disabled={busy || waitS !== null}
        >
          {codePage ? "Verify" : "Sign in"}
        </button>
        {codePage && (
          <button
            type="button"
            className="btn btn-ghost btn-block"
            disabled={busy}
            onClick={back}
          >
            Back
          </button>
        )}
      </form>
    </main>
  );
}
