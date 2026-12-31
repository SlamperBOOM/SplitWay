# Connect to VLESS Reality on Windows 11

[Русский](vless-reality.ru.md) · [All guides](../../README.md#guides)

For one server, use the full `vless://` link. For a subscription URL, open **Profiles → Add profile… → Subscription**, paste the URL and click **Add subscription**.

1. Open **Profiles → Add profile… → Link or text**, paste one link and click **Import**.
2. To route only selected apps through the proxy, [set up app rules](split-tunneling.md#applications) before connecting.
3. On **Status**, select the profile and click **Connect**. Wait for **Connected** and open a site in a new connection.

## Why a link might be rejected

- With `security=reality`, the server public key `pbk` is required. Ask for the complete link if it is missing.
- Check the transport in `type`. Splitway supports TCP, WebSocket, gRPC and HTTP/2. For XHTTP, ask your provider for another transport.

When reporting a problem, include the transport and error message. Omit the full link and user ID.
