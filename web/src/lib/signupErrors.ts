import { APIError } from './api/client';
import { extractErrorMessage } from './stores/app.svelte';
import { TurnstileError } from './turnstile';

const OFFLINE = 'Couldn’t reach Receipt Club. Check your connection and try again.';

/** `details.retry_after_seconds` on the two email limits. */
export function retryAfterSeconds(err: APIError): number | null {
  const seconds = Number(err.details?.retry_after_seconds);
  return Number.isFinite(seconds) && seconds > 0 ? Math.ceil(seconds) : null;
}

function formatWait(seconds: number | null): string {
  if (seconds === null) return 'later';
  if (seconds < 60) return `in ${seconds} second${seconds === 1 ? '' : 's'}`;
  const minutes = Math.ceil(seconds / 60);
  return `in ${minutes} minute${minutes === 1 ? '' : 's'}`;
}

interface SignupErrorContext {
  googleEnabled: boolean;
  /** Whether the form ran the bot check at all. */
  botCheck: boolean;
}

/** What to tell someone when the signup form fails. Mentions Google only where it is offered. */
export function signupErrorMessage(err: unknown, { googleEnabled, botCheck }: SignupErrorContext): string {
  const orGoogle = googleEnabled ? ', or use Continue with Google' : '';

  if (err instanceof TurnstileError) {
    if (err.reason === 'timeout') return `The bot check took too long. Try again${orGoogle}.`;
    if (err.reason === 'failed') return `The bot check didn’t go through. Try again${orGoogle}.`;
    return `The bot check couldn’t load. An ad blocker or privacy extension may be blocking it. Turn it off for this page and try again${orGoogle}.`;
  }
  if (!(err instanceof APIError)) return OFFLINE;

  switch (err.code) {
    case 'BOT_CHECK_FAILED':
      // Without a site key this page is older than the server's settings, so trying again can't help.
      return botCheck
        ? `The bot check didn’t go through. Try again${orGoogle}.`
        : `Refresh this page and try again${orGoogle}.`;
    case 'BOT_CHECK_UNAVAILABLE':
      return `The bot check isn’t working right now. Try again in a few minutes${orGoogle}.`;
    case 'EMAIL_SEND_FAILED':
      return `We couldn’t email your code. Check the address and try again${orGoogle}.`;
    case 'SIGNUP_UNAVAILABLE':
      return googleEnabled
        ? 'Email signup isn’t available right now. Use Continue with Google instead.'
        : 'Email signup isn’t available right now. Please try again later.';
    default:
      return codeErrorMessage(err);
  }
}

/** Failures the form and the code step share. */
export function codeErrorMessage(err: unknown): string {
  if (!(err instanceof APIError)) return OFFLINE;
  switch (err.code) {
    case 'EMAIL_SEND_FAILED':
      return 'We couldn’t email a new code. Please try again.';
    case 'EMAIL_LIMIT_REACHED':
      return `We’ve sent this address several codes already. Try again ${formatWait(retryAfterSeconds(err))}.`;
    case 'RESEND_TOO_SOON':
      return `We just sent this address a code. You can get another ${formatWait(retryAfterSeconds(err))}.`;
    default:
      return extractErrorMessage(err);
  }
}
