import type { PopupState } from "./popupController";

export interface PopupView {
  edgeUrlValue: string;
  /** The token is bound to one gateway, so its URL is fixed until logout. */
  edgeUrlReadOnly: boolean;
  pairButtonText: string;
  showLogout: boolean;
  showReconnect: boolean;
  statusText: string;
  errorText: string;
}

/** Pure state -> view-model mapping; main.ts only applies this to the DOM. */
export function renderState(state: PopupState): PopupView {
  return {
    edgeUrlValue: state.edgeUrl,
    edgeUrlReadOnly: state.paired,
    pairButtonText: state.paired ? "Add pairing" : "Pair",
    showLogout: state.paired,
    showReconnect: state.paired,
    statusText: state.paired ? statusText(state) : "",
    errorText: state.error ?? "",
  };
}

function statusText(state: PopupState): string {
  if (!state.status) return "Status: unknown";
  const origins = state.status.connectedOrigins;
  return `Status: ${state.status.status} — connected: ${origins.length > 0 ? origins.join(", ") : "none"}`;
}
