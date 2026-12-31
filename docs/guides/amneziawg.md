# Set up AmneziaWG on Windows 11

[Русский](amneziawg.ru.md) · [All guides](../../README.md#guides)

Ask your server administrator or provider for a client `.conf` file.
Splitway includes the AmneziaWG engine and supports version 3.1.
For a `vpn://` link, follow the [AmneziaVPN migration guide](amnezia-import.md).

1. Open **Profiles → Add profile… → File → Choose file…** and select the configuration.
2. Find the profile in the AmneziaWG group. To use the VPN for [specific apps](split-tunneling.md#applications), assign a policy before connecting. Without one, all internet traffic uses the VPN.
3. On **Status**, select the profile, click **Connect** and wait for **Connected**.
4. Open the resource in a new connection and [check the route](check-route.md).

## If the file fails to import

An error mentioning `Jc`, `Jmin` or `Jmax` can indicate missing lines.
These three settings belong together. Try importing the original file directly.
The values depend on your server, so ask for a fresh export if the error persists.
