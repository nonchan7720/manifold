# Device tools (`provider: device`)

[← Documentation](../README.md#documentation) · [日本語](device-tools_ja.md)

Lets agents use, through Manifold, the tools of an app on a phone or a desktop. The app acts as an MCP server and opens an outbound WebSocket to Manifold. Connecting and pairing work as in the [WebMCP reverse gateway](design/webmcp-reverse-gateway.md); only the tool provider changes, from a browser tab to an app on a device. Differences between Android, iOS and desktop show up as differences in the tools the app declares. The protocol is the same.

The first half of this page covers configuring Manifold; the second half is the protocol, for people writing an app. Manifold does not ship an app.

```mermaid
sequenceDiagram
    participant Agent as AI agent
    participant M as Manifold
    participant App as Device app
    App->>M: WSS connection + auth (edge token)
    M-->>App: ready (deviceId, servers)
    App->>M: device.up
    M->>App: mcp: initialize / tools/list
    App-->>M: mcp: tool list
    Agent->>M: tools/call
    M->>M: find the device by identityKey, check its state
    M->>App: mcp: tools/call
    App-->>M: mcp: CallToolResult
    M-->>Agent: CallToolResult
```

## Configuration

```yaml
identities:
  oauth:
    source: jwt
    issuer: https://idp.example.com
    jwksURL: https://idp.example.com/.well-known/jwks.json

mcpServers:
  phone:
    description: Device tools
    transport: reverse
    provider: device
    identity: oauth
    packs: [device, browser, files]
    callTimeout: 60s
```

| Field | Type | Description |
| ----- | ---- | ----------- |
| `provider` | string | Who provides the tools: `webmcp` (default, a browser tab) or `device` (an app on a device). Only for `transport: reverse` |
| `packs` | []string | Packs that may be exposed (letters, digits and `-`). Every pack is allowed when omitted; an empty list, or `packs:` with no value, is an error. Only for `provider: device` |
| `identity` | string | The `identities` profile that identifies the caller. Not needed with `gateway.edge.pairing.type: static` (see [User identification](design/webmcp-reverse-gateway.md#user-identification-identity-profiles)) |
| `callTimeout` | duration | Limit for each `tools/call`, `initialize` and `tools/list` (default `60s`). With several `provider: device` servers, `initialize` and `tools/list` use the longest one |

`origin` is not accepted. [`tools`](tool-selection.md) filtering, [authorization](authorization.md), [guardrails](guardrails.md) and the [audit log](audit-log.md) work as on any other server.

- A tool's **pack** is the part of its name `{pack}_{tool}` before the first `_` (`browser` for `browser_navigate`). When `packs` is set, tools of other packs, and tools whose names don't have this form, are neither listed nor callable.
- **Each user has one device per `identity` profile.** When another device connects, it takes over and the earlier connection is closed. With `pairing.type: static` everyone is the same user, so there is one device for the whole gateway.
- One device serves every `provider: device` server that uses the `identity` profile it was paired for. To have it serve the servers of another profile too, [add a code](#pairing). Give the servers different `packs` to expose the same device's tools separately.
- Connections live in the process's memory, so run a [single replica](kubernetes.md), as for WebMCP.
- **Before rolling back to 1.33.x or earlier, remove the `provider: device` servers from the configuration.** Those versions do not know `provider` and fail to start, reporting that `origin` is missing. They also cannot tell a code for a device apart: entering one that was already issued in the browser extension shows it as paired although it does not work (it cannot publish the tools of a tab). Ask users not to enter a code they received before the rollback (a code is valid for 5 minutes). Also ask them not to enter any code in the app while rolled back: those versions cannot refuse the code of a WebMCP server entered in the app. They add a WebMCP pairing to the current token if the app sends it, and issue a new WebMCP token if the app sends none or an invalid one. The pairing stays after you upgrade again. If that happened, upgrade first, then [revoke](#pairing) the device from the app and pair it again.

### Who can operate the device

Anyone who can call `/mcp/{name}` as a user can call the tools of that user's device. Devices connect from another machine, so check the following before you expose the gateway to a network.

- **Use `pairing.type: remote` (the default).** `static` does not authenticate callers: anyone who can reach the gateway can operate the paired device, or replace it with their own. Use it only where nobody but trusted clients can reach the gateway, such as with an app on the same machine. Combining `static` with `provider: device` logs a warning at startup.
- **`source: header` of an `identity` does not verify the header's value.** If the header carries a user ID, anyone who can reach the gateway directly can send someone else's ID and operate that person's device. Let only requests through a proxy that sets the header itself reach the gateway, or use `jwt` or `introspection`.
- **Set `packs` to only the packs you need.** When omitted, every tool the app has enabled is exposed.

## Pairing

1. The agent calls the server's `create_pairing_code` and shows the 8-digit code to the user.
2. The user enters the code in the app.
3. The app sends `{"code": "12345678", "provider": "device"}` to `POST /edge/pair` and receives `{"token": "<edge token>", "deviceId": "dev_..."}`. A failure is answered with `{"error": "<code>"}`.

| Status | `error` | What the app does |
| ------ | ------- | ----------------- |
| `400` | `invalid_code` | The code is wrong, expired or already used. Ask the user to enter it again or to get a new one |
| `400` | `webmcp_code` | The code is from a WebMCP server. Ask the user for a code issued by a device server |
| `400` | `invalid_request` | The body has the wrong shape. Send `code` as a string and `provider` as `"device"` |
| `429` | `rate_limited` | Too many attempts from one IP address. Wait |
| `500` | `internal_error` | The gateway has a problem. The code may have been used up, so get a new one if it keeps failing |

An edge token expires after 30 days without use.

An edge token works only for the kind of server that issued its code. A token received with a code from a `provider: device` server cannot publish the tools of a browser tab (WebMCP), and the token of a browser extension cannot publish the tools of a device. Entering a code from a `provider: device` server in the browser extension is refused with `400` (`device_code`). The code is not used up, so it can still be entered in the app.

The other way around, a code from a WebMCP server entered in the app is refused with `400` (`webmcp_code`) when the app sends `"provider": "device"`. That code is not used up either. Without `provider`, it is not refused and is answered with `200`. If the token is already paired for a device, connecting does not reveal the mistake, so always send it.

To add a server that uses another `identity` profile, send `{"code": "...", "provider": "device", "token": "<current edge token>"}`; it is added to the same token. If the current token was revoked or has expired, a new token is issued instead, so always store the `token` and `deviceId` of the response. A connected device does not pick it up until it reconnects, so close the `/edge/ws` connection and open a new one after it succeeds.

To revoke a device, the app sends `{"token": "<edge token>"}` to `POST /edge/unpair`. A connected device is disconnected with `4401` right away and can no longer be called, and its tools disappear from the list. Every connection that uses the same edge token is closed. Success is answered with `204` (also for an unknown token). On `500` the token may not have been revoked, so keep it and send the request again. Every pairing has its own edge token, so devices and browser extensions that were paired separately are unaffected. A token to which codes of both kinds were added works for both, but revoking it also applies to both.

### Revoking a lost device

When the device is not at hand, an operator revokes it with `manifold edge`, one device at a time. The command uses the gateway's config file and store, so run it where the gateway runs (on Kubernetes, `kubectl exec deploy/manifold -- manifold edge ...`).

```bash
# List the devices a user has connected, most recently seen first
manifold edge devices -c config --profile oauth --user alice

# Revoke one device
manifold edge revoke -c config dev_0123456789abcdef0123456789abcdef
```

```text
DEVICE ID                             PLATFORM  MODEL    LAST SEEN             STATUS
dev_0123456789abcdef0123456789abcdef  android   SC-54G   2027-01-01T04:10:00Z  active
```

- `--user` is the value the `identity` profile resolves (`sub` by default with `source: jwt`). You can pass the `identity` value of the [audit log](audit-log.md) (recorded when `audit.enabled: true`) to `--identity` instead, which is required for a profile with `hash: true`. With `pairing.type: static`, neither `--user` nor `--identity` is needed.
- If you know the `deviceId`, for example from the application log, you can revoke the device without using `devices`.
- A revoked device cannot connect until it is paired again. If it is connected, it is disconnected with `4401` within 2 minutes (while the gateway cannot read the store it stays connected, and is disconnected within 2 minutes after the store is readable again). Other devices are unaffected.
- Every pairing gets its own `deviceId`, so a device that was paired again can have several rows. When a device is lost, revoke all of its `active` rows.
- The `STATUS` `expired` means that the device was not revoked with this command but its edge token no longer works: it has not connected for 30 days, or an operator deleted the key from the store.
- `PLATFORM` and `MODEL` are what the device reported. Devices seen in the last 60 days are listed, up to 100 per user. The record is updated when a device connects and about once a minute while it stays connected. When updates for devices of the same user overlap on different pods, one can be missing from the list. It returns with the next update, but a device that disconnects before that is not listed until it connects again (it can still be revoked if you know its `deviceId`).
- Only a device that has connected, after pairing, to a gateway version with this feature can be listed or revoked. While you are back on a version without this feature, connecting does not extend the record, so a device that last connected to a version with this feature more than 60 days ago cannot be listed or revoked either until it connects again. A device whose token gained another user is not listed for that user until it next connects (or, if it is connected, until it is updated within 2 minutes).
- To stop a device that is not listed and whose `deviceId` you do not know, revoke every edge token. Make sure no pod on 1.32.x or earlier is left, then delete from the store the keys starting with `edge:token:` first and those starting with `sha256/edge:token:` second (with `redis.key_prefix` set on Redis, both start with that value). Connected devices are disconnected within 2 minutes, as with a revocation above. Everything, browser extensions included, then has to be paired again. Even if you do not, the device stops working once it has not connected for 30 days.
- It needs a `redis` or `sqlite` store. Other processes cannot use the in-memory store, so restart the gateway instead, which revokes every device.
- There is no HTTP API for this, because the gateway has no way to authenticate an administrator.

## Errors

In these cases the agent gets a tool error (`isError: true`) whose text it can pass on to the user. The text is in Japanese, like the WebMCP gateway's.

| Situation | Meaning of the text |
| --------- | ------------------- |
| Not paired, or not connected | The device is not connected. Open the app and pair it |
| A pack that needs the foreground was called in the background | The app is not in the foreground. Open it |
| A pack that needs the screen on was called while it is off | The device's screen is off. Turn it on |
| The device was switched to another one during the call | The device has been switched. Fetch the tool list again |

When only the connection is lost, the tools stay in the agent's list, because reconnecting brings them back. After the device that published them sends `device.down`, or is revoked, only `create_pairing_code` is left. If an operator revokes a disconnected device, or the device disconnects after being revoked while the gateway cannot read the store, the gateway cannot notice, so the tools stay in the list until another device connects or the gateway restarts (calls do not reach the device).

Calling a tool that `packs` does not allow is an "unknown tool" error instead, connected or not.

## Protocol for apps

Connect to `GET /edge/ws` with a WebSocket. Every frame is JSON text and carries `"v": 1`. Do not send an `Origin` header: `/edge/ws`, `/edge/pair` and `/edge/unpair` answer `403` to a request with any `Origin` other than a browser extension's (`http` / `https`, and also `null`, `file://`, `capacitor://localhost` and so on). Some WebSocket libraries add one on their own.

| Frame | Direction | Contents |
| ----- | --------- | -------- |
| `auth` | app → Manifold | The first frame, within 5 seconds. `token` is the edge token |
| `ready` | Manifold → app | Authenticated. `heartbeatSec`, `deviceId`, `servers` (`name` and `packs` of every `provider: device` server in the configuration, including those of `identity` profiles the device is not paired for; no `packs` means every pack is allowed). The last two are present only when connected with an edge token for a device and the configuration has a `provider: device` server. `origins` is for the extension; ignore it |
| `device.up` | app → Manifold | Starts the device session (below) |
| `device.down` | app → Manifold | Ends the device session. `appSession` must be that of the running `device.up`; otherwise nothing is stopped and an `error` is returned. Also stops an earlier connection of the same edge token that is still open, and refuses a `device.up` that arrives on it later (both are closed with `4409`) |
| `device.state` | app → Manifold | A state change. `appSession`, `state`; only the changed fields are needed |
| `mcp` | both | `appSession`, `payload` (unmodified MCP JSON-RPC) |
| `ping` / `pong` | both | The app sends `ping` every `heartbeatSec`. Manifold closes the connection when no data at all arrives for 40 seconds. While a large frame is being sent, it stays open as long as data keeps arriving. Pings in WebSocket control frames do not count, so a library's automatic ping is no substitute |
| `error` | Manifold → app | `message` holds the reason. The connection stays open |

- After an `error` for `device.up`, the tools of that `device.up` are not published. Fix the cause and send `device.up` again. A list published earlier stays visible to agents, and a device session that is already running keeps working. The exception is a `device.up` sent again on the same connection with the `appSession` of the device session running on it: once Manifold starts connecting to the app, the earlier session has ended, so if it then fails, calls return a "not connected" tool error until a `device.up` succeeds. Not answering `initialize` or `tools/list` within the limit (`callTimeout`) is also an `error`.
- `mcp` and `device.state` with an `appSession` other than that of the running `device.up` are ignored without an `error`.
- A frame that is not valid JSON, or has a field of the wrong type, such as an `appSession` that is not a string, closes the whole connection with `1007`.

### `device.up`

```jsonc
{
  "v": 1,
  "type": "device.up",
  "deviceId": "dev_...",          // from pairing or ready
  "appSession": "9f2c...",        // a new UUID per connection (up to 256 bytes)
  "device": {"platform": "android", "model": "SC-54G", "osVersion": "16", "appVersion": "0.1.0"},
  "packs": [
    {"name": "device", "enabled": true},
    {"name": "browser", "enabled": true, "requires": ["foreground", "screenOn"]},
    {"name": "files", "enabled": false, "reason": "permission_denied"}
  ],
  "state": {"foreground": true, "screenOn": true, "charging": false, "network": "cellular"}
}
```

- A `deviceId` that is not the edge token's gets an `error`.
- `packs` and `device` are for display and diagnostics (they are logged), not for deciding what is exposed. The exception is `packs[].requires`, the state the pack's tools need: Manifold checks it against `state` and refuses a call that doesn't meet it without sending it to the app. The values are `foreground` and `screenOn`; unknown ones are ignored. `packs` is limited to 64 entries and 64 KiB.
- Of `state`, Manifold only uses `foreground` and `screenOn` (booleans). A field that was never sent refuses nothing. Add other fields freely.
- A connection carries one device session. To change `appSession`, send `device.down` first.

### When the connection closes

| Code | Reason | What the app does |
| ---- | ------ | ----------------- |
| `4401` | The edge token is invalid or was revoked | Do not reconnect; ask the user to pair again |
| `4409` | Replaced by a later `device.up`, from another device of the same user or from a newer connection of the same device. Or `device.up` was sent on an earlier connection of the same device while a newer one is in use. Or `device.down` was sent on a newer connection of the same device | **Do not reconnect automatically** (the two devices would keep disconnecting each other). Reconnect when the user asks. If the app opened a new connection itself and the old one closes with this code, keep using the new one |
| Others | Network loss, Manifold restarting, ... | Reconnect with exponential backoff (1 s → 30 s, with jitter) and send `device.up` with a new `appSession` |

Calls in progress fail when the connection is lost.

### The app's MCP server

- Answer `initialize` and declare `tools` with `listChanged: true`. Manifold connects with MCP `2025-11-25` and sends `initialize` first; it does not use `server/discover` or `subscriptions/listen`.
- Answer a request you don't support with the JSON-RPC error `-32601` instead of ignoring it.
- `tools/list` returns, in one page, only the tools that can be called right now. Leave out those that can't be, for lack of a permission or because their pack is disabled. Send `notifications/tools/list_changed` when the list changes.
- Name tools `{pack}_{tool}`, and set `readOnlyHint` and `destructiveHint` correctly. Manifold passes them to the agent as they are.
- Report failures as a result with `isError: true`, not as a JSON-RPC error. That includes the user declining a confirmation dialog and a missing permission; word it so the agent can decide what to do next.
- Keep an internal timeout shorter than `callTimeout` and return an error result yourself. Stop, if possible, on `notifications/cancelled`.
- A frame can be up to 16 MiB. A larger one closes the whole connection with `1009`, so scale images down. Binary data in results is not moved to [`storage`](files.md) and replaced with a resource link.
- `notifications/progress` is not relayed to the agent.

### Events

The app can report what happens on the device as a notification in an `mcp` frame.

```jsonc
{
  "jsonrpc": "2.0",
  "method": "notifications/device/event",
  "params": {
    "type": "notification.received",
    "at": "2027-01-01T00:51:00+09:00",
    "data": {}
  }
}
```

- `type` is required and a string. `at` is optional, but must be a string if present (a number such as epoch seconds is not accepted). Each can be up to 128 bytes.
- It is a notification, so it has no `id`.
- Send it after `device.up` has connected, in an `mcp` frame with the same `appSession`.

Anything of a different shape, or longer than that, is dropped without an `error`.

Manifold records events in the [audit log](audit-log.md). It does not relay them to agents, and drops them when `audit.enabled` is `false`. `data` is recorded only when `audit.includeArguments` is `true` (default `false`), and even then not when it is larger than 16 KiB.

It accepts up to 60 events a minute from each device, counting those of the wrong shape, and drops the rest. The following events are also missing from the audit log and are not written again later (a warning or an error goes to the application log, unless that cannot be written either):

- Events that arrive while writes are behind and 256 events from all devices are already waiting, for example because the output of the audit log is stalled.
- Events whose write fails, for example because the disk is full. A partial line can remain.
- During [shutdown](tool-metrics.md#shutdown-grace-period-on-kubernetes), events that arrive after the wait for in-flight requests has ended, and those still not written 5 seconds later.

Events are not resent across reconnections.

### Keeping the app safe

- On the code entry screen, warn users to enter only a code they got from their own agent. Entering someone else's code lets that person's agent operate the device. Do not fill in and submit a code automatically from a link, QR code or notification.
- Protect the edge token with the OS's secure storage (Android Keystore, iOS Keychain, ...).
- Disable every pack by default, and list in `tools/list` only those the user enabled. With Manifold's `packs` and authorization, that makes three gates.
- Ask for confirmation by default before running destructive tools and tools that send data out.
- Always show that an agent is operating the device, with a one-tap kill switch. To stop, send `device.down`.
- Keep a record of operations on the device too.
