export const clientID = "identity-account-frontend";

// Only Identity can see the rotating HttpOnly cookie. Never forward a
// workspace refresh token or put an admin credential in browser storage.
export async function rotate() {
  const response = await fetch("/oauth2/token", {
    method:"POST", credentials:"same-origin", cache:"no-store", redirect:"error", signal:AbortSignal.timeout(10_000),
    body:new URLSearchParams({client_id:clientID, grant_type:"refresh_token"}),
  });
  const data = await response.json().catch(() => null);
  return {status:response.status, error:data?.error, token:data?.access_token, ttl:data?.expires_in};
}
