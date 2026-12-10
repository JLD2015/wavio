# HILP push gateway API, version 2027-01

**Optional: for native apps only.** The reference client is a PWA, which gets Web Push
straight from the Inbox server (Client API, section 9), and the reference stack runs no
gateway. This interface stays so that anyone's native iOS or Android app can work with any
server.

Apple and Google deliver pushes only for the publisher of an app, with the publisher's
credentials. A self-hosted Inbox server can't hold those for every app, so, as in Matrix,
**the app's publisher runs a push gateway** and the server posts wake-ups to it. The app
tells the server which gateway to use when it registers a pusher (Client API, section 9).

The gateway receives no content: only the event, the Ask id, the urgency and the badge
count. It stores nothing.

## Notify

```
POST /_hilp/push/v1/notify
Content-Type: application/json
Authorization: Bearer <token>        (only if the gateway is configured with one)
```

```json
{
  "notification": {
    "event": "ask",
    "ask": "01JF3Q8Z5W7G2K4M9P6R1T3V5X",
    "urgency": "normal",
    "counts": {"open": 2},
    "server": "https://inbox.fernhill.example",
    "devices": [
      {"app_id": "example.fernhill.hilp.ios", "pushkey": "<APNs device token>", "data": {}}
    ]
  }
}
```

| Field | Values |
| --- | --- |
| `event` | `ask` (a new Ask or follow-up to show), `reminder` (an unanswered Ask, again), `closed` (the Ask was withdrawn or expired: remove its notification; no alert), `sync` (something changed: update the badge; no alert) |
| `ask` | The Ask's id (for `ask`, `reminder` and `closed`); empty for `sync` |
| `urgency` | `low`, `normal`, `critical` |
| `counts.open` | The badge |
| `devices` | Up to 100: the pushers the server holds for this person's verified devices on this gateway |

Answer `200` with the push keys the platform reported as dead, which the server then
deletes:

```json
{"rejected": ["<pushkey>"]}
```

An unknown `app_id` is also rejected. `GET /_hilp/push/v1/healthz` answers `ok`.

## What the gateway sends

- **APNs** (HTTP/2, token authentication with the publisher's `.p8` key): see the Client API,
  section 9, for the payload. `apns-push-type` is `alert` with priority 10 (5 for `low`), or
  `background` with priority 5 for `sync` and `closed` (the app removes the notification
  whose `thread-id`/identifier is the Ask id); `apns-collapse-id` is the Ask id; it expires
  after 24 hours. A `410`, `BadDeviceToken`, `Unregistered` or `DeviceTokenNotForTopic`
  rejects the key.
- **FCM** (HTTP v1 with a service account): a data-only message, priority `high` for
  `normal` and `critical`, `normal` otherwise; `UNREGISTERED` rejects the key.

## Implementations

The reference stack has no gateway: its app is a PWA, and the server sends Web Push itself.
