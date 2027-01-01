import { createPopupController } from "./popupController";
import { renderState } from "./view";
import "./popup.css";

const controller = createPopupController({
  storageArea: chrome.storage.local,
  sendRuntimeMessage: (message) => chrome.runtime.sendMessage(message),
});

const form = document.querySelector<HTMLFormElement>("#pair-form");
const edgeUrlInput = document.querySelector<HTMLInputElement>("#edge-url");
const codeInput = document.querySelector<HTMLInputElement>("#pairing-code");
const pairButton = document.querySelector<HTMLButtonElement>("#pair-button");
const logoutButton = document.querySelector<HTMLButtonElement>("#logout-button");
const reconnectButton = document.querySelector<HTMLButtonElement>("#reconnect-button");
const statusParagraph = document.querySelector<HTMLElement>("#status");
const errorParagraph = document.querySelector<HTMLElement>("#error");

function render(state: Awaited<ReturnType<typeof controller.loadState>>) {
  const view = renderState(state);
  if (edgeUrlInput) {
    edgeUrlInput.value = view.edgeUrlValue;
    edgeUrlInput.readOnly = view.edgeUrlReadOnly;
  }
  if (pairButton) pairButton.textContent = view.pairButtonText;
  if (logoutButton) logoutButton.hidden = !view.showLogout;
  if (reconnectButton) reconnectButton.hidden = !view.showReconnect;
  if (statusParagraph) statusParagraph.textContent = view.statusText;
  if (errorParagraph) errorParagraph.textContent = view.errorText;
}

void controller.loadState().then(render);

form?.addEventListener("submit", (event) => {
  event.preventDefault();
  const edgeUrl = edgeUrlInput?.value.trim() ?? "";
  const code = codeInput?.value.trim() ?? "";
  void controller.pair(edgeUrl, code).then((state) => {
    // A code works only once.
    if (codeInput) codeInput.value = "";
    render(state);
  });
});

logoutButton?.addEventListener("click", () => {
  void controller.logout().then(render);
});

reconnectButton?.addEventListener("click", () => {
  reconnectButton.disabled = true;
  reconnectButton.textContent = "Reconnecting...";
  void controller.reconnect().then((state) => {
    render(state);
    reconnectButton.disabled = false;
    reconnectButton.textContent = "Reconnect";
  });
});
