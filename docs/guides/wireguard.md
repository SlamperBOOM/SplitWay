# Import a WireGuard profile into Splitway

[Русский](wireguard.ru.md) · [All guides](../../README.md#guides)

Keep your client `.conf` file out of issue reports. It contains your private key.

1. In **Profiles → Add profile…**, select **File → Choose file…**. For configuration text, paste the complete contents into **Link or text** and click **Import**.
2. Look under **AmneziaWG**. Splitway groups both formats together. A profile without obfuscation parameters uses standard WireGuard.
3. To tunnel only [selected sites](split-tunneling.md#domains), assign a whitelist. Without a policy, all internet traffic uses the VPN.
4. On **Status**, select the profile, click **Connect** and open the resource you need.

## If import fails

| Section | Required fields |
| --- | --- |
| `[Interface]` | `PrivateKey`, `Address` |
| `[Peer]` | `PublicKey`, `Endpoint` |

Splitway expects exactly one `[Peer]` section. If the file contains several peers, ask for a separate client configuration for the server you want.
