# Check whether traffic will use the VPN or connect directly

[Русский](check-route.ru.md) · [All guides](../../README.md#guides)

**Status** previews the selected profile's routing decision even before you connect. It cannot confirm server availability or show whether an existing connection has changed paths.

1. On **Status**, select the profile you plan to use.
2. Paste a URL or IP address below the diagram. For an executable, use **Choose app…**.
3. Click **Check** and look at the route and the matching rule.
4. Repeat with an unlisted destination. Expect a direct route with a whitelist and a VPN route with a blacklist.

For `https://www.example.com/news`, Splitway checks `www.example.com`. A rule for `example.com` alone misses that host. Add the [subdomain](split-tunneling.md#domains) separately.

## Troubleshoot unexpected results

| Observation | What to check |
| --- | --- |
| All internet traffic uses the VPN | Check **Profiles → Rules**. This is the default without a policy. |
| A site is set to direct but the browser uses the VPN | Check the [browser executable](split-tunneling.md#applications). Its rule takes priority. |
| A second profile changed too | In **Rules**, check which profiles share this policy. |
| A download still uses the old route | Wait a few seconds and start a new connection. Existing connections retain their route. |

Splitway checks the application first, then the exact IP address, exact domain, subdomain pattern and IP range. The longest matching pattern or narrowest range wins within its category. See [rule kinds](../user-guide.md#rule-kinds).
