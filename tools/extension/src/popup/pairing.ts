const WS_TO_HTTP_SCHEME: Record<string, string> = {
  "ws:": "http:",
  "wss:": "https:",
};

function edgeHttpOrigin(edgeUrl: string): string {
  const parsed = new URL(edgeUrl);
  const httpScheme = WS_TO_HTTP_SCHEME[parsed.protocol] ?? parsed.protocol;
  return `${httpScheme}//${parsed.host}`;
}

/**
 * Exchanges a short-lived pairing code for a long-lived edge token via
 * POST {edgeURL origin}/edge/pair, per
 * docs/design/webmcp-reverse-gateway_ja.md ("pairing モード").
 *
 * With existingToken (one this same gateway issued), the gateway adds the
 * code's identity to that token and returns it, so the servers already paired
 * keep working. It issues a new token if existingToken is no longer valid.
 */
export async function exchangePairingCode(
  edgeUrl: string,
  code: string,
  fetchImpl: typeof fetch = fetch,
  existingToken?: string,
): Promise<string> {
  const response = await fetchImpl(`${edgeHttpOrigin(edgeUrl)}/edge/pair`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ code, token: existingToken }),
  });

  if (!response.ok) {
    throw new Error(`pairing failed with status ${response.status}`);
  }

  const data = (await response.json()) as { token?: string };
  if (!data.token) {
    throw new Error("pairing response did not include an edge token");
  }
  return data.token;
}

const REVOKE_TIMEOUT_MS = 5000;

/**
 * Revokes an edge token on the gateway via POST {edgeURL origin}/edge/unpair,
 * so that a leaked copy of it stops working too.
 */
export async function revokeEdgeToken(
  edgeUrl: string,
  token: string,
  fetchImpl: typeof fetch = fetch,
): Promise<void> {
  const response = await fetchImpl(`${edgeHttpOrigin(edgeUrl)}/edge/unpair`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token }),
    // The popup may be closed right after the click; let the request finish.
    keepalive: true,
    signal: AbortSignal.timeout(REVOKE_TIMEOUT_MS),
  });
  if (!response.ok) {
    throw new Error(`revocation failed with status ${response.status}`);
  }
}
