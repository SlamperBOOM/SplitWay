# Move an AmneziaVPN profile to Splitway

[Русский](amnezia-import.ru.md) · [All guides](../../README.md#guides)

Splitway reads the embedded AmneziaWG client configuration from a `vpn://` export.
You'll need to recreate routing rules from the original app separately.

1. Obtain an AmneziaWG client export. For a `.conf` file, follow the [file import guide](amneziawg.md).
2. Copy the complete link, including `vpn://`. Keep it private because it grants access to the server.
3. In Splitway, open **Profiles → Add profile… → Link or text**, paste the link and click **Import**.
4. For split tunneling, [set up rules for apps and domains](split-tunneling.md).
5. Disconnect the previous VPN session. On **Status**, select the new profile and click **Connect**. Check your usual resources before removing the old profile.

## If Splitway cannot find an AmneziaWG configuration

A `vpn://` export can contain a profile for a different protocol.
Ask for an AmneziaWG client file or import a supported protocol's native configuration through [Profiles](../user-guide.md#profiles).
