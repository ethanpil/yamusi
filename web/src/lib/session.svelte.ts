import { api, ApiError, call, onUnauthorized } from './api/client';

export type SessionStatus = 'loading' | 'unreachable' | 'login' | 'ready';

/** Whether this browser may use yamusi. */
export class Session {
  status = $state<SessionStatus>('loading');
  /** True when an admin password protects yamusi. */
  passwordSet = $state(false);
  version = $state('');
  /** The server was updated since this page loaded, so the page is still the old app. */
  outdated = $state(false);
  /** Why the server refused to say more, or empty if it didn't answer. */
  refusal = $state('');

  /**
   * Asks the server. If it doesn't answer, an open page stays open, because the live connection
   * already shows that it's lost.
   */
  async refresh(): Promise<void> {
    try {
      await this.#load();
    } catch (error) {
      this.refusal = error instanceof ApiError && error.status === 403 ? error.message : '';
      if (this.status === 'loading') this.status = 'unreachable';
    }
  }

  async login(password: string): Promise<void> {
    await call(api.POST('/api/v1/login', { body: { password } }));
    await this.#load();
    if (this.status !== 'ready') {
      throw new Error(
        "Couldn't sign in. Allow cookies for this site and try again.",
      );
    }
  }

  async logout(): Promise<void> {
    await call(api.POST('/api/v1/logout'));
    await this.refresh();
  }

  async #load(): Promise<void> {
    const info = await call(api.GET('/api/v1/session'));
    this.passwordSet = info.passwordSet;
    if (this.version && this.version !== info.version) this.outdated = true;
    this.version = info.version;
    this.status = info.passwordSet && !info.authenticated ? 'login' : 'ready';
  }

  /** The server refused a request, so the login ran out or was revoked. */
  expire(): void {
    this.status = 'login';
  }
}

export const session = new Session();
onUnauthorized(() => session.expire());
