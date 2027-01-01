import { GET_STATUS_MESSAGE } from "../background/app";
import type { EdgeStatusSnapshot } from "../background/app";
import { REAUTHENTICATE_MESSAGE, RECONNECT_REQUEST_MESSAGE } from "../shared/messages";
import { clearEdgeToken, getEdgeSettings, saveEdgeToken, saveEdgeUrl } from "../shared/storage";
import { exchangePairingCode, revokeEdgeToken } from "./pairing";

export interface PopupState {
  edgeUrl: string;
  paired: boolean;
  status: EdgeStatusSnapshot | undefined;
  error: string | undefined;
}

export interface PopupControllerDeps {
  storageArea: chrome.storage.StorageArea;
  fetchImpl?: typeof fetch;
  /** Queries the background service worker's current edge connection status. */
  sendRuntimeMessage: (message: unknown) => Promise<unknown>;
}

export interface PopupController {
  loadState: () => Promise<PopupState>;
  /**
   * Pairs with the gateway at edgeUrl. While already paired, adds the code's
   * identity to the stored token instead; edgeUrl is then ignored, because the
   * token must only ever be sent to the gateway that issued it.
   */
  pair: (edgeUrl: string, code: string) => Promise<PopupState>;
  logout: () => Promise<PopupState>;
  reconnect: () => Promise<PopupState>;
}

export function createPopupController(deps: PopupControllerDeps): PopupController {
  async function queryStatus(): Promise<EdgeStatusSnapshot | undefined> {
    try {
      return (await deps.sendRuntimeMessage(GET_STATUS_MESSAGE)) as EdgeStatusSnapshot;
    } catch {
      // The background service worker may not have started yet (e.g. right
      // after install), or there's nothing paired to report on.
      return undefined;
    }
  }

  async function loadState(): Promise<PopupState> {
    const settings = await getEdgeSettings(deps.storageArea);
    const paired = Boolean(settings.edgeToken);
    return {
      edgeUrl: settings.edgeUrl ?? "",
      paired,
      status: paired ? await queryStatus() : undefined,
      error: undefined,
    };
  }

  return {
    loadState,
    async pair(edgeUrl, code) {
      const stored = await getEdgeSettings(deps.storageArea);
      const existingToken = stored.edgeUrl ? stored.edgeToken : undefined;
      const gatewayUrl = existingToken && stored.edgeUrl ? stored.edgeUrl : edgeUrl;
      if (!existingToken) await saveEdgeUrl(gatewayUrl, deps.storageArea);
      try {
        const token = await exchangePairingCode(gatewayUrl, code, deps.fetchImpl, existingToken);
        await saveEdgeToken(token, deps.storageArea);
        if (token === existingToken) {
          // Storage did not change, so the background saw nothing; the live
          // connection only carries the identities the token had when it
          // authenticated.
          await deps.sendRuntimeMessage(REAUTHENTICATE_MESSAGE).catch(() => undefined);
        }
        return await loadState();
      } catch (error) {
        return {
          ...(await loadState()),
          error: error instanceof Error ? error.message : String(error),
        };
      }
    },
    async logout() {
      const { edgeUrl, edgeToken } = await getEdgeSettings(deps.storageArea);
      // Clear first: the background drops its connection when the token goes
      // away, and logging out must work even if the gateway is unreachable.
      await clearEdgeToken(deps.storageArea);
      if (!edgeUrl || !edgeToken) return loadState();
      // Send the request before anything else is awaited: the popup may close
      // right after the click, and only a request already sent survives that.
      const failure = revokeEdgeToken(edgeUrl, edgeToken, deps.fetchImpl).then(
        () => undefined,
        (error: unknown) => (error instanceof Error ? error.message : String(error)),
      );
      const state = await loadState();
      const reason = await failure;
      if (reason === undefined) return state;
      return {
        ...state,
        error: `Logged out here, but the gateway could not revoke the token (${reason}). It expires after 30 days without use.`,
      };
    },
    async reconnect() {
      try {
        await deps.sendRuntimeMessage(RECONNECT_REQUEST_MESSAGE);
      } catch {
        // Background may be unreachable; loadState() reflects what it can.
      }
      return loadState();
    },
  };
}
