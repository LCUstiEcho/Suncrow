const TOKEN_KEY = "suncrow_token";
const DEFAULT_COOKIE_MAX_AGE = 24 * 60 * 60; // matches the default server-side session TTL

export interface CurrentUser {
  id: string;
  name: string;
  username: string;
  email: string;
  avatar: string;
  role: string;
}

// clearTokenCookie expires the route-guard cookie with the same attributes
// setToken uses, so every path that ends a session leaves no cookie behind.
function clearTokenCookie(): void {
  const secure = window.location.protocol === "https:" ? "; Secure" : "";
  document.cookie = `${TOKEN_KEY}=; path=/; max-age=0; SameSite=Lax${secure}`;
}

// clearSession ends the session after the API answered 401: it drops the
// stored token and the route-guard cookie and sends the browser to /login.
export function clearSession(): void {
  if (typeof window === "undefined") return;
  localStorage.removeItem(TOKEN_KEY);
  clearTokenCookie();
  window.location.href = "/login";
}

export const auth = {
  getToken(): string | null {
    if (typeof window === "undefined") return null;
    // Mock demo: no real login; return a fake token so the route guard allows going straight into the main UI.
    return localStorage.getItem(TOKEN_KEY) ?? (process.env.NEXT_PUBLIC_MOCK === "1" ? "mock-demo" : null);
  },

  setToken(token: string, maxAgeSeconds = DEFAULT_COOKIE_MAX_AGE): void {
    localStorage.setItem(TOKEN_KEY, token);
    // Also write a cookie for the Next.js route guard (src/proxy.ts), which only
    // checks that it is present. It holds a marker, not the token: the API takes
    // the session from the Authorization header only, and a cookie the browser
    // sends on its own must not carry a credential.
    const secure = window.location.protocol === "https:" ? "; Secure" : "";
    document.cookie = `${TOKEN_KEY}=1; path=/; max-age=${maxAgeSeconds}; SameSite=Lax${secure}`;
  },

  clearToken(): void {
    localStorage.removeItem(TOKEN_KEY);
    clearTokenCookie();
  },

  // Parse the current user from the JWT payload's sub field; display only, no signature verification.
  getCurrentUser(): CurrentUser | null {
    const token = this.getToken();
    if (!token) return null;
    try {
      const parts = token.split(".");
      if (parts.length !== 3) return null;
      // base64url → base64
      const payload = JSON.parse(atob(parts[1].replace(/-/g, "+").replace(/_/g, "/")));
      // New tokens carry the numeric user id in sub. Until the profile endpoint
      // supplies the display identity, the single-account UI still shows Suncrow.
      const subject = String(payload.sub ?? "");
      const username = /^\d+$/.test(subject) ? "Suncrow" : subject || "Suncrow";
      const name = username === "Suncrow" ? "Suncrow" : username;
      return { id: "1", name, username, email: "", avatar: "", role: "operator" };
    } catch {
      return null;
    }
  },
};
